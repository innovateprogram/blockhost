package offsite

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testService(t *testing.T) (*Service, string) {
	data := t.TempDir()
	target := t.TempDir()
	s := New(data)
	s.MountDir = filepath.Join(data, "mnt")
	s.Mount = func(ctx context.Context, c Config, dir string) error {
		os.Remove(dir)
		return os.Symlink(target, dir)
	}
	s.Unmount = func(dir string) error { return os.Remove(dir) }
	return s, target
}

func TestCopyAndPrune(t *testing.T) {
	s, target := testService(t)
	if _, err := s.Set(Config{Kind: "usb", Device: "1234-ABCD", Keep: 2}); err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	var logs []string
	log := func(m string) { logs = append(logs, m) }
	for _, n := range []string{"2026-01-01_00-00-00.zip", "2026-01-02_00-00-00.zip", "2026-01-03_00-00-00.zip"} {
		p := filepath.Join(src, n)
		os.WriteFile(p, []byte(n), 0o644)
		s.Copy(context.Background(), "abcdef123456", "My World!", p, log)
	}
	dir := filepath.Join(target, "BlockHost", "My World (abcdef12)")
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 || entries[0].Name() != "2026-01-02_00-00-00.zip" {
		t.Fatalf("%v %v", entries, logs)
	}
	st := s.Status()
	if st.LastFile != "2026-01-03_00-00-00.zip" || st.LastError != "" || st.Busy {
		t.Fatalf("%+v", st)
	}
	if s2 := New(filepath.Dir(s.path)); s2.Status().LastFile != st.LastFile || s2.Status().Device != "1234-ABCD" {
		t.Fatal("not saved")
	}
}

func TestCopyError(t *testing.T) {
	s, _ := testService(t)
	s.Set(Config{Kind: "usb", Device: "1234-ABCD"})
	s.Mount = func(context.Context, Config, string) error { return errors.New("the USB drive is not plugged in") }
	var logs []string
	s.Copy(context.Background(), "id", "x", "/nonexistent", func(m string) { logs = append(logs, m) })
	if !strings.Contains(s.Status().LastError, "not plugged in") || !strings.Contains(strings.Join(logs, "\n"), "is fine") {
		t.Fatalf("%+v %v", s.Status(), logs)
	}
}

func TestSetShare(t *testing.T) {
	s, _ := testService(t)
	st, err := s.Set(Config{Kind: "share", Share: `\\DESKTOP-1\Backups\`, Username: "kai", Password: "pw"})
	if err != nil || st.Share != "//DESKTOP-1/Backups" || !st.HasPassword {
		t.Fatalf("%+v %v", st, err)
	}
	st, _ = s.Set(Config{Kind: "share", Share: `\\DESKTOP-1\Backups`, Username: "kai"})
	if !st.HasPassword {
		t.Fatal("password dropped")
	}
	for _, c := range []Config{{Kind: "share", Share: `\\PC`}, {Kind: "usb"}, {Kind: "nfs"}, {Kind: "share", Share: `\\PC\a,b`}} {
		if _, err := s.Set(c); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	st, _ = s.Set(Config{Kind: "off"})
	if st.HasPassword || st.Share != "" {
		t.Fatalf("%+v", st)
	}
}

func TestDrivesFrom(t *testing.T) {
	js := `{"blockdevices":[
	{"name":"sda","path":"/dev/sda","uuid":null,"size":64000000000,"fstype":null,"tran":"sata","rm":false,"type":"disk","model":"SSD","mountpoints":[null],"children":[
		{"name":"sda1","uuid":"AAAA","fstype":"ext4","type":"part","mountpoints":["/"]}]},
	{"name":"sdb","path":"/dev/sdb","size":32000000000,"tran":"usb","rm":true,"type":"disk","model":"SanDisk ","mountpoints":[null],"children":[
		{"name":"sdb1","uuid":"1234-ABCD","label":"STICK","size":32000000000,"fstype":"exfat","type":"part","mountpoints":[null]}]},
	{"name":"sdc","tran":"usb","rm":true,"type":"disk","mountpoints":[null],"children":[
		{"name":"sdc1","uuid":"BBBB","fstype":"iso9660","type":"part","mountpoints":["/run/live/medium"]}]}
	]}`
	devs, err := parseLsblk([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	d := drivesFrom(devs)
	if len(d) != 1 || d[0].UUID != "1234-ABCD" || d[0].Model != "SanDisk" || d[0].Label != "STICK" {
		t.Fatalf("%+v", d)
	}
}
