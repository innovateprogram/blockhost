package files

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxTextSize = 2 << 20

var (
	ErrOutside  = errors.New("path is outside the server folder")
	ErrNotText  = errors.New("file is not a text file")
	ErrTooLarge = errors.New("file is too large to edit here")
	ErrRoot     = errors.New("the server folder itself cannot be changed")
	ErrBadName  = errors.New("invalid file name")
)

type OffsetError struct{ Expected int64 }

func (e *OffsetError) Error() string {
	return fmt.Sprintf("upload offset mismatch, expected %d", e.Expected)
}

type Entry struct {
	Name     string    `json:"name"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Link     bool      `json:"link,omitempty"`
}

type Root struct {
	dir      string
	uid, gid int
}

func (r *Root) SetOwner(uid, gid int) { r.uid, r.gid = uid, gid }

func (r *Root) own(p string) {
	if r.uid < 0 {
		return
	}
	for p != r.dir && r.inside(p) {
		os.Lchown(p, r.uid, r.gid)
		p = filepath.Dir(p)
	}
}

func (r *Root) ownTree(dir string) {
	if r.uid < 0 {
		return
	}
	r.own(dir)
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			os.Lchown(p, r.uid, r.gid)
		}
		return nil
	})
}

func New(dir string) (*Root, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	return &Root{dir: real, uid: -1, gid: -1}, nil
}

func Clean(rel string) string {
	return strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(rel, "\\", "/")), "/")
}

func (r *Root) inside(p string) bool {
	return p == r.dir || strings.HasPrefix(p, r.dir+string(os.PathSeparator))
}

func (r *Root) Resolve(rel string) (string, error) {
	rel = Clean(rel)
	full := filepath.Join(r.dir, filepath.FromSlash(rel))
	probe := full
	var tail []string
	for {
		real, err := filepath.EvalSymlinks(probe)
		if err == nil {
			out := filepath.Join(append([]string{real}, tail...)...)
			if !r.inside(out) {
				return "", ErrOutside
			}
			return out, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return "", ErrOutside
		}
		tail = append([]string{filepath.Base(probe)}, tail...)
		probe = parent
	}
}

func (r *Root) resolveNoFollow(rel string) (string, error) {
	rel = Clean(rel)
	if rel == "" {
		return "", ErrRoot
	}
	parent, err := r.Resolve(path.Dir(rel))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, path.Base(rel)), nil
}

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00") && len(name) <= 255
}

func (r *Root) List(rel string) ([]Entry, error) {
	dir, err := r.Resolve(rel)
	if err != nil {
		return nil, err
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".bh-upload-") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		e := Entry{Name: de.Name(), Dir: de.IsDir(), Size: info.Size(), Modified: info.ModTime().UTC()}
		if info.Mode()&fs.ModeSymlink != 0 {
			e.Link = true
			if st, err := os.Stat(filepath.Join(dir, de.Name())); err == nil {
				e.Dir = st.IsDir()
				e.Size = st.Size()
			}
		}
		if e.Dir {
			e.Size = 0
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (r *Root) Mkdir(rel string) error {
	if !validName(path.Base(Clean(rel))) {
		return ErrBadName
	}
	p, err := r.Resolve(rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		return err
	}
	r.own(p)
	return nil
}

func (r *Root) Rename(from, to string) error {
	if !validName(path.Base(Clean(to))) {
		return ErrBadName
	}
	src, err := r.resolveNoFollow(from)
	if err != nil {
		return err
	}
	dst, err := r.resolveNoFollow(to)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", path.Base(Clean(to)))
	}
	return os.Rename(src, dst)
}

func (r *Root) Delete(rel string) error {
	p, err := r.resolveNoFollow(rel)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(p); err != nil {
		return err
	}
	return os.RemoveAll(p)
}

func (r *Root) Open(rel string) (*os.File, os.FileInfo, error) {
	p, err := r.Resolve(rel)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func (r *Root) ReadText(rel string) (string, error) {
	f, info, err := r.Open(rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if info.IsDir() {
		return "", ErrNotText
	}
	if info.Size() > MaxTextSize {
		return "", ErrTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxTextSize+1))
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return "", ErrNotText
	}
	return string(b), nil
}

func (r *Root) WriteText(rel, content string) error {
	if len(content) > MaxTextSize {
		return ErrTooLarge
	}
	p, err := r.Resolve(rel)
	if err != nil {
		return err
	}
	if Clean(rel) == "" {
		return ErrRoot
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(p); err == nil {
		if st.IsDir() {
			return ErrNotText
		}
		mode = st.Mode().Perm()
	}
	tmp := p + ".bh-tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	r.own(p)
	return nil
}

func (r *Root) partPath(dest string) string {
	h := sha1.Sum([]byte(dest))
	return filepath.Join(filepath.Dir(dest), ".bh-upload-"+hex.EncodeToString(h[:8]))
}

func (r *Root) UploadChunk(rel string, offset, total int64, body io.Reader) (int64, error) {
	if !validName(path.Base(Clean(rel))) {
		return 0, ErrBadName
	}
	dest, err := r.Resolve(rel)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return 0, err
	}
	part := r.partPath(dest)
	var f *os.File
	if offset == 0 {
		f, err = os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	} else {
		st, serr := os.Stat(part)
		if serr != nil {
			return 0, &OffsetError{Expected: 0}
		}
		if st.Size() != offset {
			return 0, &OffsetError{Expected: st.Size()}
		}
		f, err = os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0o644)
	}
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(body, total-offset+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	received := offset + n
	if received > total {
		os.Remove(part)
		return 0, errors.New("upload is larger than announced")
	}
	if received == total {
		if st, err := os.Lstat(dest); err == nil && st.IsDir() {
			os.Remove(part)
			return 0, fmt.Errorf("%s is a folder", path.Base(Clean(rel)))
		}
		if err := os.Rename(part, dest); err != nil {
			return 0, err
		}
		r.own(dest)
	}
	return received, nil
}

func (r *Root) Extract(rel, destRel string, log func(string)) (int, error) {
	src, err := r.Resolve(rel)
	if err != nil {
		return 0, err
	}
	return r.ExtractFile(src, destRel, log)
}

func (r *Root) ExtractFile(src, destRel string, log func(string)) (int, error) {
	dest, err := r.Resolve(destRel)
	if err != nil {
		return 0, err
	}
	zr, err := zip.OpenReader(src)
	if err != nil {
		return 0, err
	}
	defer zr.Close()
	if len(zr.File) > 200000 {
		return 0, errors.New("zip has too many entries")
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return 0, err
	}
	defer r.ownTree(dest)
	n := 0
	for _, zf := range zr.File {
		name := Clean(zf.Name)
		if name == "" || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		target := filepath.Join(dest, filepath.FromSlash(name))
		if !r.inside(target) || !strings.HasPrefix(target, dest+string(os.PathSeparator)) {
			return n, ErrOutside
		}
		mode := zf.Mode()
		if mode&fs.ModeSymlink != 0 {
			continue
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return n, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return n, err
		}
		if real, err := filepath.EvalSymlinks(filepath.Dir(target)); err != nil || !r.inside(real) {
			return n, ErrOutside
		}
		if err := writeZipFile(zf, target); err != nil {
			return n, err
		}
		n++
		if log != nil && n%500 == 0 {
			log(fmt.Sprintf("Extracted %d files...", n))
		}
	}
	return n, nil
}

func writeZipFile(zf *zip.File, target string) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	os.Remove(target)
	perm := zf.Mode().Perm() | 0o600
	if perm&0o111 != 0 {
		perm = 0o755
	} else {
		perm = 0o644
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if !zf.Modified.IsZero() {
		os.Chtimes(target, zf.Modified, zf.Modified)
	}
	return nil
}

func ZipDir(w io.Writer, dir string, prefix string, include func(rel string, d fs.DirEntry) bool) error {
	zw := zip.NewWriter(w)
	if err := AddDir(zw, dir, prefix, include); err != nil {
		zw.Close()
		return err
	}
	return zw.Close()
}

func AddDir(zw *zip.Writer, dir string, prefix string, include func(rel string, d fs.DirEntry) bool) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if include != nil && !include(rel, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		name := path.Join(prefix, rel)
		if d.IsDir() {
			_, err := zw.CreateHeader(&zip.FileHeader{Name: name + "/", Modified: info.ModTime()})
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = name
		hdr.Method = zip.Deflate
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		_, err = io.Copy(fw, f)
		f.Close()
		return err
	})
}
