package servers

import (
	"bufio"
	"os"
	"strings"
)

func updateProperties(path string, set map[string]string, defaults map[string]string) error {
	var lines []string
	if f, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			lines = append(lines, sc.Text())
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	seen := map[string]bool{}
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "!") {
			continue
		}
		k, _, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		seen[k] = true
		if v, ok := set[k]; ok {
			lines[i] = k + "=" + v
		}
	}
	for k, v := range set {
		if !seen[k] {
			lines = append(lines, k+"="+v)
			seen[k] = true
		}
	}
	for k, v := range defaults {
		if !seen[k] {
			lines = append(lines, k+"="+v)
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
