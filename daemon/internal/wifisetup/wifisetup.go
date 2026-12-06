package wifisetup

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

type client struct {
	base string
	http *http.Client
}

type apiError struct {
	status int
	msg    string
}

func (e *apiError) Error() string { return e.msg }

func (c *client) do(method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = res.Status
		}
		return &apiError{status: res.StatusCode, msg: e.Error}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

type network struct {
	SSID      string `json:"ssid"`
	Signal    int    `json:"signal"`
	Security  string `json:"security"`
	Saved     bool   `json:"saved"`
	Connected bool   `json:"connected"`
}

type netStatus struct {
	Online     bool `json:"online"`
	Interfaces []struct {
		Name      string   `json:"name"`
		Addresses []string `json:"addresses"`
	} `json:"interfaces"`
}

var in = bufio.NewReader(os.Stdin)

func readLine() (string, error) {
	s, err := in.ReadString('\n')
	if err != nil && s == "" {
		return "", err
	}
	return strings.TrimRight(s, "\r\n"), nil
}

func readSecret() (string, error) {
	fd := int(os.Stdin.Fd())
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err == nil {
		t := *old
		t.Lflag &^= unix.ECHO
		t.Lflag |= unix.ECHONL
		unix.IoctlSetTermios(fd, unix.TCSETS, &t)
		defer unix.IoctlSetTermios(fd, unix.TCSETS, old)
	}
	return readLine()
}

func bars(signal int) string {
	n := (signal + 24) / 25
	if n > 4 {
		n = 4
	}
	return "[" + strings.Repeat("#", n) + strings.Repeat(" ", 4-n) + "]"
}

func secLabel(s string) string {
	switch s {
	case "open":
		return "Open"
	case "sae":
		return "WPA3"
	case "wpa":
		return "WPA"
	case "wep":
		return "WEP"
	case "enterprise":
		return "802.1X"
	}
	return s
}

func pad(s string, n int) string {
	w := utf8.RuneCountInString(s)
	if w > n {
		r := []rune(s)
		return string(r[:n-1]) + "~"
	}
	return s + strings.Repeat(" ", n-w)
}

func Main(args []string) int {
	fs := flag.NewFlagSet("wifi-setup", flag.ContinueOnError)
	base := fs.String("api", "http://127.0.0.1", "address of the local BlockHost daemon")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	jar, _ := cookiejar.New(nil)
	c := &client{base: strings.TrimRight(*base, "/"), http: &http.Client{Jar: jar, Timeout: 2 * time.Minute}}

	fmt.Print("\033[2J\033[H")
	fmt.Println()
	fmt.Println("  BlockHost OS - network setup")
	fmt.Println("  ----------------------------")
	fmt.Println()
	fmt.Println("  This server has no network connection.")
	fmt.Println("  Plug in a network cable, or connect to Wi-Fi below.")
	fmt.Println()

	var st netStatus
	for i := 0; ; i++ {
		if err := c.do("GET", "/api/network", nil, &st); err == nil {
			break
		} else if i == 30 {
			fmt.Println("  The BlockHost daemon is not responding:", err)
			time.Sleep(5 * time.Second)
			return 1
		}
		time.Sleep(time.Second)
	}
	if st.Online {
		return 0
	}

	go func() {
		for {
			time.Sleep(3 * time.Second)
			var s netStatus
			if c.do("GET", "/api/network", nil, &s) == nil && s.Online {
				addr := ""
				for _, ifc := range s.Interfaces {
					if len(ifc.Addresses) > 0 {
						addr = ifc.Addresses[0]
						break
					}
				}
				fmt.Printf("\n\n  Network connected (%s %s). Returning to the login screen...\n", "address", addr)
				time.Sleep(3 * time.Second)
				os.Exit(0)
			}
		}
	}()

	var auth struct {
		SetupDone bool `json:"setupDone"`
	}
	if err := c.do("GET", "/api/auth/state", nil, &auth); err != nil {
		fmt.Println("  The BlockHost daemon is not responding:", err)
		time.Sleep(5 * time.Second)
		return 1
	}
	if auth.SetupDone {
		ok := false
		for tries := 0; tries < 3 && !ok; tries++ {
			fmt.Print("  Admin password: ")
			pw, err := readSecret()
			if err != nil {
				return 1
			}
			if err := c.do("POST", "/api/auth/login", map[string]string{"password": pw}, nil); err != nil {
				fmt.Println("  " + err.Error())
				continue
			}
			ok = true
		}
		if !ok {
			return 1
		}
		fmt.Println()
	}

	for {
		fmt.Println("  Scanning for Wi-Fi networks...")
		var nets []network
		if err := c.do("POST", "/api/network/wifi/scan", nil, &nets); err != nil {
			fmt.Println("  " + err.Error())
		}
		if len(nets) > 20 {
			nets = nets[:20]
		}
		fmt.Println()
		if len(nets) == 0 {
			fmt.Println("  No Wi-Fi networks found.")
		}
		for i, n := range nets {
			mark := ""
			if n.Connected {
				mark = "  connected"
			} else if n.Saved {
				mark = "  saved"
			}
			fmt.Printf("  %2d  %s %s  %-6s%s\n", i+1, pad(n.SSID, 32), bars(n.Signal), secLabel(n.Security), mark)
		}
		fmt.Println()
		fmt.Println("   r  Scan again     h  Hidden network     s  Skip")
		fmt.Println()
		fmt.Print("  Choose a network: ")
		choice, err := readLine()
		if err != nil {
			return 1
		}
		choice = strings.ToLower(strings.TrimSpace(choice))
		var ssid, sec string
		hidden := false
		switch {
		case choice == "s" || choice == "q":
			return 0
		case choice == "r" || choice == "":
			fmt.Println()
			continue
		case choice == "h":
			fmt.Print("  Network name: ")
			ssid, err = readLine()
			if err != nil {
				return 1
			}
			ssid = strings.TrimSpace(ssid)
			hidden = true
			sec = "wpa"
		default:
			n, err := strconv.Atoi(choice)
			if err != nil || n < 1 || n > len(nets) {
				fmt.Println("  Type a number from the list, r, h or s.")
				fmt.Println()
				continue
			}
			ssid = nets[n-1].SSID
			sec = nets[n-1].Security
		}
		if ssid == "" {
			continue
		}
		password := ""
		if sec != "open" {
			if hidden {
				fmt.Print("  Password (leave empty for an open network): ")
			} else {
				fmt.Printf("  Password for %s: ", ssid)
			}
			password, err = readSecret()
			if err != nil {
				return 1
			}
		}
		fmt.Printf("  Connecting to %s...\n", ssid)
		var res struct {
			SSID      string   `json:"ssid"`
			Addresses []string `json:"addresses"`
		}
		err = c.do("POST", "/api/network/wifi/connect", map[string]any{"ssid": ssid, "password": password, "hidden": hidden}, &res)
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) && ae.status == http.StatusUnauthorized {
				fmt.Println("  Your login expired. Restarting network setup.")
				time.Sleep(3 * time.Second)
				return 1
			}
			fmt.Println("  " + err.Error())
			fmt.Println()
			continue
		}
		addr := "waiting for an address"
		if len(res.Addresses) > 0 {
			addr = res.Addresses[0]
		}
		fmt.Printf("\n  Connected to %s (%s).\n", res.SSID, addr)
		time.Sleep(4 * time.Second)
		return 0
	}
}
