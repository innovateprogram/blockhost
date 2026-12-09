package upnp

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrNoGateway = errors.New("no router answered UPnP requests")

type Gateway struct {
	ControlURL  string
	ServiceType string
	LocalIP     string
	client      *http.Client
}

type Fault struct {
	Code        int
	Description string
}

func (f *Fault) Error() string {
	if f.Description != "" {
		return fmt.Sprintf("the router refused (%d %s)", f.Code, f.Description)
	}
	return fmt.Sprintf("the router refused (error %d)", f.Code)
}

var serviceTypes = []string{
	"urn:schemas-upnp-org:service:WANIPConnection:2",
	"urn:schemas-upnp-org:service:WANIPConnection:1",
	"urn:schemas-upnp-org:service:WANPPPConnection:1",
}

func Discover(ctx context.Context, wait time.Duration) (*Gateway, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	dst := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}
	for _, st := range []string{"urn:schemas-upnp-org:device:InternetGatewayDevice:1", "urn:schemas-upnp-org:device:InternetGatewayDevice:2", "urn:schemas-upnp-org:service:WANIPConnection:1"} {
		msg := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: " + st + "\r\n\r\n"
		conn.WriteToUDP([]byte(msg), dst)
	}
	deadline := time.Now().Add(wait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetReadDeadline(deadline)
	seen := map[string]bool{}
	buf := make([]byte, 2048)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			return nil, ErrNoGateway
		}
		loc := header(string(buf[:n]), "location")
		if loc == "" || seen[loc] {
			continue
		}
		seen[loc] = true
		if g, err := FromDescription(ctx, loc); err == nil {
			return g, nil
		}
	}
}

func header(resp, name string) string {
	for _, line := range strings.Split(resp, "\r\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type device struct {
	Services []struct {
		ServiceType string `xml:"serviceType"`
		ControlURL  string `xml:"controlURL"`
	} `xml:"serviceList>service"`
	Devices []device `xml:"deviceList>device"`
}

type root struct {
	URLBase string `xml:"URLBase"`
	Device  device `xml:"device"`
}

func findService(d device) (string, string) {
	for _, want := range serviceTypes {
		if u := findType(d, want); u != "" {
			return want, u
		}
	}
	return "", ""
}

func findType(d device, want string) string {
	for _, s := range d.Services {
		if strings.TrimSpace(s.ServiceType) == want {
			return strings.TrimSpace(s.ControlURL)
		}
	}
	for _, c := range d.Devices {
		if u := findType(c, want); u != "" {
			return u
		}
	}
	return ""
}

func FromDescription(ctx context.Context, location string) (*Gateway, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r root
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return nil, err
	}
	st, ctl := findService(r.Device)
	if ctl == "" {
		return nil, errors.New("the router has no WAN connection service")
	}
	base, err := url.Parse(location)
	if err != nil {
		return nil, err
	}
	if r.URLBase != "" {
		if b, err := url.Parse(strings.TrimSpace(r.URLBase)); err == nil {
			base = b
		}
	}
	c, err := base.Parse(ctl)
	if err != nil {
		return nil, err
	}
	g := &Gateway{ControlURL: c.String(), ServiceType: st, client: client}
	if host := base.Hostname(); host != "" {
		if conn, err := net.Dial("udp4", net.JoinHostPort(host, "1900")); err == nil {
			g.LocalIP = conn.LocalAddr().(*net.UDPAddr).IP.String()
			conn.Close()
		}
	}
	return g, nil
}

type envelope struct {
	Body struct {
		Fault *struct {
			Detail struct {
				Error struct {
					Code        int    `xml:"errorCode"`
					Description string `xml:"errorDescription"`
				} `xml:"UPnPError"`
			} `xml:"detail"`
		} `xml:"Fault"`
		Inner struct {
			Values []struct {
				XMLName xml.Name
				Value   string `xml:",chardata"`
			} `xml:",any"`
		} `xml:",any"`
	} `xml:"Body"`
}

func (g *Gateway) call(ctx context.Context, action string, args [][2]string) (map[string]string, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	b.WriteString(`<u:` + action + ` xmlns:u="` + g.ServiceType + `">`)
	for _, a := range args {
		b.WriteString("<" + a[0] + ">")
		xml.EscapeText(&b, []byte(a[1]))
		b.WriteString("</" + a[0] + ">")
	}
	b.WriteString(`</u:` + action + `></s:Body></s:Envelope>`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.ControlURL, strings.NewReader(b.String()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+g.ServiceType+"#"+action+`"`)
	client := g.client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var env envelope
	if err := xml.NewDecoder(bytes.NewReader(body)).Decode(&env); err != nil {
		return nil, fmt.Errorf("the router sent an unreadable answer (HTTP %d)", resp.StatusCode)
	}
	if f := env.Body.Fault; f != nil {
		return nil, &Fault{Code: f.Detail.Error.Code, Description: f.Detail.Error.Description}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the router answered HTTP %d", resp.StatusCode)
	}
	out := map[string]string{}
	for _, v := range env.Body.Inner.Values {
		out[v.XMLName.Local] = strings.TrimSpace(v.Value)
	}
	return out, nil
}

func (g *Gateway) ExternalIP(ctx context.Context) (string, error) {
	out, err := g.call(ctx, "GetExternalIPAddress", nil)
	if err != nil {
		return "", err
	}
	ip := out["NewExternalIPAddress"]
	if net.ParseIP(ip) == nil {
		return "", errors.New("the router did not report its internet address")
	}
	return ip, nil
}

func (g *Gateway) AddPortMapping(ctx context.Context, port int, proto, desc string, lease int) error {
	_, err := g.call(ctx, "AddPortMapping", [][2]string{
		{"NewRemoteHost", ""},
		{"NewExternalPort", strconv.Itoa(port)},
		{"NewProtocol", proto},
		{"NewInternalPort", strconv.Itoa(port)},
		{"NewInternalClient", g.LocalIP},
		{"NewEnabled", "1"},
		{"NewPortMappingDescription", desc},
		{"NewLeaseDuration", strconv.Itoa(lease)},
	})
	return err
}

func (g *Gateway) DeletePortMapping(ctx context.Context, port int, proto string) error {
	_, err := g.call(ctx, "DeletePortMapping", [][2]string{
		{"NewRemoteHost", ""},
		{"NewExternalPort", strconv.Itoa(port)},
		{"NewProtocol", proto},
	})
	return err
}

type Mapping struct {
	Client  string
	Port    int
	Enabled bool
}

func (g *Gateway) PortMapping(ctx context.Context, port int, proto string) (*Mapping, error) {
	out, err := g.call(ctx, "GetSpecificPortMappingEntry", [][2]string{
		{"NewRemoteHost", ""},
		{"NewExternalPort", strconv.Itoa(port)},
		{"NewProtocol", proto},
	})
	if err != nil {
		return nil, err
	}
	m := &Mapping{Client: out["NewInternalClient"], Enabled: out["NewEnabled"] != "0"}
	m.Port, _ = strconv.Atoi(out["NewInternalPort"])
	if net.ParseIP(m.Client) == nil {
		return nil, errors.New("the router did not say where the port goes")
	}
	return m, nil
}

func Shared(ip string) bool {
	a := net.ParseIP(ip)
	if a == nil {
		return true
	}
	if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() {
		return true
	}
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	return cgnat.Contains(a)
}

func PublicIP(ctx context.Context) (string, error) {
	g, err := Discover(ctx, 3*time.Second)
	if err != nil {
		return "", err
	}
	ip, err := g.ExternalIP(ctx)
	if err != nil {
		return "", err
	}
	if Shared(ip) {
		return "", errors.New("the router's address is not public")
	}
	return ip, nil
}
