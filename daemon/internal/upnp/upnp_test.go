package upnp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const desc = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0"><device>
<deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType>
<deviceList><device><deviceType>urn:schemas-upnp-org:device:WANDevice:1</deviceType>
<deviceList><device><deviceType>urn:schemas-upnp-org:device:WANConnectionDevice:1</deviceType>
<serviceList><service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType>
<controlURL>/ctl/IPConn</controlURL></service></serviceList>
</device></deviceList></device></deviceList></device></root>`

func fakeRouter(t *testing.T, mappings map[string]string, refuse bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/desc.xml" {
			io.WriteString(w, desc)
			return
		}
		if r.URL.Path != "/ctl/IPConn" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		action := r.Header.Get("SOAPAction")
		switch {
		case strings.Contains(action, "#GetExternalIPAddress"):
			io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetExternalIPAddressResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1"><NewExternalIPAddress>203.0.113.7</NewExternalIPAddress></u:GetExternalIPAddressResponse></s:Body></s:Envelope>`)
		case strings.Contains(action, "#AddPortMapping") && refuse:
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>725</errorCode><errorDescription>OnlyPermanentLeasesSupported</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
		case strings.Contains(action, "#AddPortMapping"):
			mappings["add"] = string(body)
			io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:AddPortMappingResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1"/></s:Body></s:Envelope>`)
		case strings.Contains(action, "#GetSpecificPortMappingEntry") && mappings["existing"] != "":
			io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetSpecificPortMappingEntryResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1"><NewInternalPort>25565</NewInternalPort><NewInternalClient>`+mappings["existing"]+`</NewInternalClient><NewEnabled>1</NewEnabled><NewPortMappingDescription>AllForOne</NewPortMappingDescription><NewLeaseDuration>0</NewLeaseDuration></u:GetSpecificPortMappingEntryResponse></s:Body></s:Envelope>`)
		case strings.Contains(action, "#GetSpecificPortMappingEntry"):
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>714</errorCode><errorDescription>NoSuchEntryInArray</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
}

func TestGateway(t *testing.T) {
	m := map[string]string{}
	srv := fakeRouter(t, m, false)
	defer srv.Close()
	ctx := context.Background()
	g, err := FromDescription(ctx, srv.URL+"/desc.xml")
	if err != nil {
		t.Fatal(err)
	}
	if g.ControlURL != srv.URL+"/ctl/IPConn" || g.ServiceType != "urn:schemas-upnp-org:service:WANIPConnection:1" {
		t.Fatalf("gateway %+v", g)
	}
	if g.LocalIP != "127.0.0.1" {
		t.Fatalf("local ip %q", g.LocalIP)
	}
	ip, err := g.ExternalIP(ctx)
	if err != nil || ip != "203.0.113.7" {
		t.Fatalf("external ip %q %v", ip, err)
	}
	if err := g.AddPortMapping(ctx, 25565, "TCP", "BlockHost <Test>", 3600); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<NewExternalPort>25565</NewExternalPort>", "<NewInternalClient>127.0.0.1</NewInternalClient>", "BlockHost &lt;Test&gt;", "<NewLeaseDuration>3600</NewLeaseDuration>"} {
		if !strings.Contains(m["add"], want) {
			t.Fatalf("request missing %s: %s", want, m["add"])
		}
	}
}

func TestFault(t *testing.T) {
	srv := fakeRouter(t, map[string]string{}, true)
	defer srv.Close()
	g, err := FromDescription(context.Background(), srv.URL+"/desc.xml")
	if err != nil {
		t.Fatal(err)
	}
	err = g.AddPortMapping(context.Background(), 25565, "TCP", "x", 3600)
	f, ok := err.(*Fault)
	if !ok || f.Code != 725 || f.Description != "OnlyPermanentLeasesSupported" {
		t.Fatalf("fault %#v", err)
	}
}

func TestPortMapping(t *testing.T) {
	m := map[string]string{}
	srv := fakeRouter(t, m, true)
	defer srv.Close()
	ctx := context.Background()
	g, err := FromDescription(ctx, srv.URL+"/desc.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.PortMapping(ctx, 25565, "TCP"); err == nil {
		t.Fatal("expected no entry")
	}
	m["existing"] = "192.168.0.30"
	ex, err := g.PortMapping(ctx, 25565, "TCP")
	if err != nil || ex.Client != "192.168.0.30" || ex.Port != 25565 || !ex.Enabled {
		t.Fatalf("mapping %+v %v", ex, err)
	}
}

func TestShared(t *testing.T) {
	for ip, want := range map[string]bool{"203.0.113.7": false, "8.8.8.8": false, "192.168.1.1": true, "10.2.3.4": true, "100.72.1.1": true, "garbage": true} {
		if Shared(ip) != want {
			t.Fatalf("Shared(%s) != %v", ip, want)
		}
	}
}
