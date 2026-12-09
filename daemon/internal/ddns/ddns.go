package ddns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Field struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder,omitempty"`
	Secret      bool   `json:"secret,omitempty"`
}

type Provider struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Help   string  `json:"help"`
	Fields []Field `json:"fields"`
}

var Providers = []Provider{
	{ID: "duckdns", Name: "DuckDNS", Help: "Free. Sign in at duckdns.org, add a subdomain and copy your token.", Fields: []Field{
		{Key: "domain", Label: "Subdomain", Placeholder: "myserver (for myserver.duckdns.org)"},
		{Key: "token", Label: "Token", Secret: true},
	}},
	{ID: "noip", Name: "No-IP", Help: "Free hostnames that must be confirmed every 30 days. Use your No-IP username and password, or a DDNS key.", Fields: []Field{
		{Key: "domain", Label: "Hostname", Placeholder: "myserver.ddns.net"},
		{Key: "username", Label: "Username or DDNS key username"},
		{Key: "token", Label: "Password or DDNS key password", Secret: true},
	}},
	{ID: "dynu", Name: "Dynu", Help: "Free. Use your Dynu username and password (or the IP update password).", Fields: []Field{
		{Key: "domain", Label: "Hostname", Placeholder: "myserver.freeddns.org"},
		{Key: "username", Label: "Username"},
		{Key: "token", Label: "Password", Secret: true},
	}},
	{ID: "freedns", Name: "FreeDNS (afraid.org)", Help: "Free. On the Dynamic DNS page, open the update URL for your host and copy the token after /u/.", Fields: []Field{
		{Key: "domain", Label: "Hostname", Placeholder: "myserver.mooo.com"},
		{Key: "token", Label: "Update token", Secret: true},
	}},
	{ID: "cloudflare", Name: "Cloudflare", Help: "For a domain you own on Cloudflare. Create an API token with Zone > DNS > Edit. The A record is created if it is missing.", Fields: []Field{
		{Key: "domain", Label: "Record name", Placeholder: "mc.example.com"},
		{Key: "zone", Label: "Zone (your domain)", Placeholder: "example.com"},
		{Key: "token", Label: "API token", Secret: true},
	}},
	{ID: "namecheap", Name: "Namecheap", Help: "For a domain on Namecheap. Turn on Dynamic DNS for the domain and copy its password.", Fields: []Field{
		{Key: "domain", Label: "Host", Placeholder: "mc (or @ for the domain itself)"},
		{Key: "zone", Label: "Domain", Placeholder: "example.com"},
		{Key: "token", Label: "Dynamic DNS password", Secret: true},
	}},
	{ID: "dyndns2", Name: "Other (DynDNS protocol)", Help: "Most other providers (DynDNS, Strato, OVH, Google Domains, deSEC, IONOS and many routers) accept this. Enter their update server.", Fields: []Field{
		{Key: "url", Label: "Update server", Placeholder: "https://members.dyndns.org/nic/update"},
		{Key: "domain", Label: "Hostname", Placeholder: "myserver.example.com"},
		{Key: "username", Label: "Username"},
		{Key: "token", Label: "Password", Secret: true},
	}},
	{ID: "custom", Name: "Custom update URL", Help: "BlockHost opens this URL whenever your IP changes. {ip} is replaced with the new IP. Any 2xx answer counts as success.", Fields: []Field{
		{Key: "url", Label: "Update URL", Placeholder: "https://example.com/update?key=abc&ip={ip}", Secret: true},
		{Key: "domain", Label: "Address players use", Placeholder: "myserver.example.com"},
	}},
	{ID: "sslip", Name: "sslip.io (no account)", Help: "No sign-up. The name contains your IP, so it changes when your IP changes.", Fields: nil},
	{ID: "nipio", Name: "nip.io (no account)", Help: "No sign-up. The name contains your IP, so it changes when your IP changes.", Fields: nil},
}

func provider(id string) (Provider, bool) {
	for _, p := range Providers {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

type Config struct {
	Provider string `json:"provider"`
	Domain   string `json:"domain,omitempty"`
	Username string `json:"username,omitempty"`
	Token    string `json:"token,omitempty"`
	Zone     string `json:"zone,omitempty"`
	URL      string `json:"url,omitempty"`
}

type Status struct {
	Provider string     `json:"provider"`
	Domain   string     `json:"domain,omitempty"`
	Username string     `json:"username,omitempty"`
	Zone     string     `json:"zone,omitempty"`
	URL      string     `json:"url,omitempty"`
	HasToken bool       `json:"hasToken"`
	Address  string     `json:"address,omitempty"`
	IP       string     `json:"ip,omitempty"`
	State    string     `json:"state"`
	Message  string     `json:"message,omitempty"`
	Error    string     `json:"error,omitempty"`
	Updated  *time.Time `json:"updated,omitempty"`
	Checked  *time.Time `json:"checked,omitempty"`
}

type Service struct {
	mu       sync.Mutex
	file     string
	cfg      Config
	ip       string
	sentIP   string
	sentAt   time.Time
	checked  time.Time
	err      string
	message  string
	kick     chan struct{}
	Client   *http.Client
	PublicIP func(ctx context.Context) (string, error)
	Endpoint map[string]string
}

func New(dataDir string) *Service {
	s := &Service{
		file:   filepath.Join(dataDir, "ddns.json"),
		kick:   make(chan struct{}, 1),
		Client: &http.Client{Timeout: 20 * time.Second},
		Endpoint: map[string]string{
			"duckdns":    "https://www.duckdns.org/update",
			"noip":       "https://dynupdate.no-ip.com/nic/update",
			"dynu":       "https://api.dynu.com/nic/update",
			"freedns":    "https://sync.afraid.org/u/",
			"cloudflare": "https://api.cloudflare.com/client/v4",
			"namecheap":  "https://dynamicdns.park-your-domain.com/update",
			"ipify":      "https://api.ipify.org",
			"icanhazip":  "https://ipv4.icanhazip.com",
		},
	}
	if b, err := os.ReadFile(s.file); err == nil {
		json.Unmarshal(b, &s.cfg)
	}
	return s
}

func clean(s string) string { return strings.TrimSpace(s) }

func (s *Service) address(cfg Config, ip string) string {
	switch cfg.Provider {
	case "duckdns":
		d := strings.TrimSuffix(strings.ToLower(cfg.Domain), ".duckdns.org")
		if d == "" {
			return ""
		}
		return d + ".duckdns.org"
	case "sslip", "nipio":
		if ip == "" {
			return ""
		}
		suffix := ".sslip.io"
		if cfg.Provider == "nipio" {
			suffix = ".nip.io"
		}
		return strings.ReplaceAll(ip, ".", "-") + suffix
	case "namecheap":
		if cfg.Domain == "" || cfg.Domain == "@" {
			return cfg.Zone
		}
		return cfg.Domain + "." + cfg.Zone
	}
	return cfg.Domain
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cfg
	st := Status{Provider: c.Provider, Domain: c.Domain, Username: c.Username, Zone: c.Zone, HasToken: c.Token != "", IP: s.ip, Error: s.err, Message: s.message, Address: s.address(c, s.ip)}
	if c.Provider == "custom" {
		st.HasToken = c.URL != ""
	} else {
		st.URL = c.URL
	}
	switch {
	case c.Provider == "":
		st.State = "off"
	case s.err != "":
		st.State = "failed"
	case !s.sentAt.IsZero():
		st.State = "ok"
	default:
		st.State = "working"
	}
	if !s.sentAt.IsZero() {
		t := s.sentAt
		st.Updated = &t
	}
	if !s.checked.IsZero() {
		t := s.checked
		st.Checked = &t
	}
	return st
}

func (s *Service) Address() string {
	st := s.Status()
	if st.State != "ok" {
		return ""
	}
	return st.Address
}

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func (s *Service) Set(c Config) (Status, error) {
	c.Provider = clean(c.Provider)
	c.Domain = strings.TrimSuffix(strings.ToLower(clean(c.Domain)), ".")
	c.Username = clean(c.Username)
	c.Zone = strings.TrimSuffix(strings.ToLower(clean(c.Zone)), ".")
	c.Token = clean(c.Token)
	c.URL = clean(c.URL)
	s.mu.Lock()
	old := s.cfg
	s.mu.Unlock()
	if c.Provider != "" {
		p, ok := provider(c.Provider)
		if !ok {
			return Status{}, &ValidationError{"choose a provider"}
		}
		if c.Provider == old.Provider {
			if c.Token == "" {
				c.Token = old.Token
			}
			if c.Provider == "custom" && c.URL == "" {
				c.URL = old.URL
			}
		}
		for _, f := range p.Fields {
			v := map[string]string{"domain": c.Domain, "username": c.Username, "token": c.Token, "zone": c.Zone, "url": c.URL}[f.Key]
			if v == "" {
				return Status{}, &ValidationError{"enter the " + strings.ToLower(f.Label)}
			}
			if len(v) > 500 {
				return Status{}, &ValidationError{strings.ToLower(f.Label) + " is too long"}
			}
		}
		if c.URL != "" {
			u, err := url.Parse(c.URL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return Status{}, &ValidationError{"the URL must start with https://"}
			}
		}
		if strings.ContainsAny(c.Domain+c.Zone+c.Username, " /?#&") {
			return Status{}, &ValidationError{"names cannot contain spaces or / ? # &"}
		}
	} else {
		c = Config{}
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return Status{}, err
	}
	if err := os.WriteFile(s.file, b, 0o600); err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	s.cfg = c
	s.sentIP = ""
	s.sentAt = time.Time{}
	s.err = ""
	s.message = ""
	s.mu.Unlock()
	return s.Status(), nil
}

func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	first := time.NewTimer(20 * time.Second)
	defer first.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-first.C:
		case <-s.kick:
		}
		s.Sync(ctx, false)
	}
}

func (s *Service) Sync(ctx context.Context, force bool) Status {
	s.mu.Lock()
	cfg := s.cfg
	sent, sentAt := s.sentIP, s.sentAt
	s.mu.Unlock()
	if cfg.Provider == "" {
		return s.Status()
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	ip, err := s.publicIP(ctx)
	now := time.Now()
	s.mu.Lock()
	s.checked = now
	if err != nil {
		s.err = "Could not find your public IP: " + err.Error()
		s.mu.Unlock()
		return s.Status()
	}
	s.ip = ip
	s.mu.Unlock()
	if !force && ip == sent && now.Sub(sentAt) < 24*time.Hour {
		return s.Status()
	}
	msg, err := s.update(ctx, cfg, ip)
	s.mu.Lock()
	if s.cfg != cfg {
		s.mu.Unlock()
		return s.Status()
	}
	if err != nil {
		s.err = err.Error()
		s.message = ""
		log.Printf("ddns %s: %v", cfg.Provider, err)
	} else {
		if ip != s.sentIP {
			log.Printf("ddns %s: %s now points to %s", cfg.Provider, s.address(cfg, ip), ip)
		}
		s.err = ""
		s.message = msg
		s.sentIP = ip
		s.sentAt = now
	}
	s.mu.Unlock()
	return s.Status()
}

func (s *Service) publicIP(ctx context.Context) (string, error) {
	if s.PublicIP != nil {
		if ip, err := s.PublicIP(ctx); err == nil && usable(ip) {
			return ip, nil
		}
	}
	var last error
	for _, k := range []string{"ipify", "icanhazip"} {
		body, err := s.get(ctx, s.Endpoint[k], nil)
		if err != nil {
			last = err
			continue
		}
		ip := strings.TrimSpace(body)
		if usable(ip) {
			return ip, nil
		}
		last = fmt.Errorf("%s answered %q", k, ip)
	}
	return "", last
}

func usable(ip string) bool {
	a := net.ParseIP(ip)
	return a != nil && a.To4() != nil && !a.IsPrivate() && !a.IsLoopback() && !a.IsUnspecified() && !a.IsLinkLocalUnicast()
}

func (s *Service) get(ctx context.Context, u string, auth *[2]string) (string, error) {
	return s.do(ctx, http.MethodGet, u, auth, nil, nil)
}

func (s *Service) do(ctx context.Context, method, u string, auth *[2]string, headers map[string]string, body io.Reader) (string, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "BlockHost/1.0 blockhost-ddns")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if auth != nil {
		req.SetBasicAuth(auth[0], auth[1])
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return "", ue.Err
		}
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	text := strings.TrimSpace(string(b))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return text, errors.New("the provider rejected the login or token")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		if len(text) > 200 {
			text = text[:200]
		}
		return text, fmt.Errorf("the provider answered HTTP %d %s", resp.StatusCode, text)
	}
	return text, nil
}

func (s *Service) update(ctx context.Context, c Config, ip string) (string, error) {
	switch c.Provider {
	case "sslip", "nipio":
		return "No update needed, the name always contains your current IP.", nil
	case "duckdns":
		sub := strings.TrimSuffix(c.Domain, ".duckdns.org")
		q := url.Values{"domains": {sub}, "token": {c.Token}, "ip": {ip}}
		body, err := s.get(ctx, s.Endpoint["duckdns"]+"?"+q.Encode(), nil)
		if err != nil {
			return "", err
		}
		if !strings.HasPrefix(body, "OK") {
			return "", errors.New("DuckDNS refused the update. Check the subdomain and token.")
		}
		return "DuckDNS updated.", nil
	case "noip", "dynu", "dyndns2":
		base := s.Endpoint[c.Provider]
		if c.Provider == "dyndns2" {
			base = c.URL
		}
		q := url.Values{"hostname": {c.Domain}, "myip": {ip}}
		sep := "?"
		if strings.Contains(base, "?") {
			sep = "&"
		}
		body, err := s.get(ctx, base+sep+q.Encode(), &[2]string{c.Username, c.Token})
		if err != nil {
			return "", err
		}
		return dyndnsResult(body)
	case "freedns":
		body, err := s.get(ctx, s.Endpoint["freedns"]+url.PathEscape(c.Token)+"/?ip="+url.QueryEscape(ip), nil)
		if err != nil {
			return "", err
		}
		l := strings.ToLower(body)
		if strings.Contains(l, "updated") || strings.Contains(l, "no ip change") || strings.Contains(l, "has not changed") {
			return "FreeDNS updated.", nil
		}
		return "", fmt.Errorf("FreeDNS answered: %s", firstLine(body))
	case "namecheap":
		host := c.Domain
		if host == "" {
			host = "@"
		}
		q := url.Values{"host": {host}, "domain": {c.Zone}, "password": {c.Token}, "ip": {ip}}
		body, err := s.get(ctx, s.Endpoint["namecheap"]+"?"+q.Encode(), nil)
		if err != nil {
			return "", err
		}
		if strings.Contains(body, "<ErrCount>0</ErrCount>") {
			return "Namecheap updated.", nil
		}
		msg := between(body, "<Err1>", "</Err1>")
		if msg == "" {
			msg = "check the host, domain and password"
		}
		return "", fmt.Errorf("Namecheap refused the update: %s", msg)
	case "cloudflare":
		return s.cloudflare(ctx, c, ip)
	case "custom":
		u := strings.ReplaceAll(c.URL, "{ip}", url.QueryEscape(ip))
		if _, err := s.get(ctx, u, nil); err != nil {
			return "", err
		}
		return "Update URL called.", nil
	}
	return "", fmt.Errorf("unknown provider %q", c.Provider)
}

func dyndnsResult(body string) (string, error) {
	code := strings.Fields(body)
	if len(code) == 0 {
		return "", errors.New("the provider sent an empty answer")
	}
	switch code[0] {
	case "good", "nochg":
		return "Updated.", nil
	case "badauth":
		return "", errors.New("wrong username or password")
	case "nohost":
		return "", errors.New("the hostname does not exist in this account")
	case "notfqdn":
		return "", errors.New("the hostname is not a full name like myserver.example.com")
	case "abuse":
		return "", errors.New("the provider blocked updates for this hostname (abuse)")
	case "!donator", "badagent":
		return "", fmt.Errorf("the provider refused the update (%s)", code[0])
	case "911", "dnserr":
		return "", errors.New("the provider has a problem, BlockHost will try again later")
	}
	return "", fmt.Errorf("the provider answered: %s", firstLine(body))
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func between(s, a, b string) string {
	_, rest, ok := strings.Cut(s, a)
	if !ok {
		return ""
	}
	v, _, _ := strings.Cut(rest, b)
	return v
}

type cfResult[T any] struct {
	Success bool `json:"success"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Result T `json:"result"`
}

func (s *Service) cfCall(ctx context.Context, c Config, method, path string, body any, out any) error {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	text, err := s.do(ctx, method, s.Endpoint["cloudflare"]+path, nil, map[string]string{"Authorization": "Bearer " + c.Token, "Content-Type": "application/json"}, r)
	if err != nil && text == "" {
		return err
	}
	var env cfResult[json.RawMessage]
	if jerr := json.Unmarshal([]byte(text), &env); jerr != nil {
		if err != nil {
			return err
		}
		return errors.New("Cloudflare sent an unreadable answer")
	}
	if !env.Success {
		if len(env.Errors) > 0 {
			return fmt.Errorf("Cloudflare: %s", env.Errors[0].Message)
		}
		return errors.New("Cloudflare refused the request")
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (s *Service) cloudflare(ctx context.Context, c Config, ip string) (string, error) {
	var zones []struct {
		ID string `json:"id"`
	}
	if err := s.cfCall(ctx, c, http.MethodGet, "/zones?name="+url.QueryEscape(c.Zone), nil, &zones); err != nil {
		return "", err
	}
	if len(zones) == 0 {
		return "", fmt.Errorf("Cloudflare has no zone called %s for this token", c.Zone)
	}
	zone := zones[0].ID
	var recs []struct {
		ID      string `json:"id"`
		Content string `json:"content"`
	}
	if err := s.cfCall(ctx, c, http.MethodGet, "/zones/"+zone+"/dns_records?type=A&name="+url.QueryEscape(c.Domain), nil, &recs); err != nil {
		return "", err
	}
	rec := map[string]any{"type": "A", "name": c.Domain, "content": ip, "ttl": 60, "proxied": false}
	if len(recs) == 0 {
		if err := s.cfCall(ctx, c, http.MethodPost, "/zones/"+zone+"/dns_records", rec, nil); err != nil {
			return "", err
		}
		return "Cloudflare record created.", nil
	}
	if recs[0].Content == ip {
		return "Cloudflare record already up to date.", nil
	}
	if err := s.cfCall(ctx, c, http.MethodPatch, "/zones/"+zone+"/dns_records/"+recs[0].ID, rec, nil); err != nil {
		return "", err
	}
	return "Cloudflare record updated.", nil
}
