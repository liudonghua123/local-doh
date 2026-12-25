package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/miekg/dns"
)

const (
	ctDNSMessage = "application/dns-message"
	ctDNSJSON    = "application/dns-json"
	maxBody      = 64 << 10
)

// protoDoH is the stats protocol label for queries
// arriving through the DoH HTTP handler. The handlers
// call Pipeline.handle directly with this constant so
// the shared Pipeline never needs per-query mutation.
const protoDoH = "doh"

// DohHandler serves RFC 8484 and Google JSON DoH on /dns-query and /resolve.
// Queries are recorded in stats with proto "doh" (the handlers
// thread the label explicitly, like DNSHandler does for the
// DNS listeners).
func DohHandler(p *Pipeline) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/dns-query", func(w http.ResponseWriter, r *http.Request) {
		// JSON negotiation on /dns-query when Accept/CT is dns-json
		if wantsJSON(r) {
			handleJSON(w, r, p)
			return
		}
		handleWire(w, r, p)
	})
	mux.HandleFunc("/resolve", func(w http.ResponseWriter, r *http.Request) {
		handleJSON(w, r, p)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<h1>local-doh</h1><p>RFC 8484: POST/GET /dns-query (application/dns-message)</p><p>Google JSON: GET /resolve?name=...&amp;type=A (application/dns-json)</p>")
	})
	return mux
}

func wantsJSON(r *http.Request) bool {
	if strings.HasPrefix(r.Header.Get("Content-Type"), ctDNSJSON) {
		return true
	}
	return strings.HasPrefix(r.Header.Get("Accept"), ctDNSJSON)
}

func handleWire(w http.ResponseWriter, r *http.Request, p *Pipeline) {
	var wire []byte
	switch r.Method {
	case http.MethodGet:
		b64 := r.URL.Query().Get("dns")
		b, err := base64.RawURLEncoding.DecodeString(b64)
		if err != nil || len(b) == 0 {
			http.Error(w, "invalid dns param", http.StatusBadRequest)
			return
		}
		wire = b
	case http.MethodPost:
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, ctDNSMessage) {
			http.Error(w, "unsupported content type", http.StatusUnsupportedMediaType)
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
		if err != nil || len(b) == 0 {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		wire = b
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	msg := new(dns.Msg)
	if err := msg.Unpack(wire); err != nil {
		http.Error(w, "malformed dns message", http.StatusBadRequest)
		return
	}
	resp := p.handle(r.Context(), msg, protoDoH)
	if resp == nil {
		http.Error(w, "upstream failure", http.StatusBadGateway)
		return
	}
	out, err := resp.Pack()
	if err != nil {
		http.Error(w, "pack failure", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", ctDNSMessage)
	w.Write(out)
}

func handleJSON(w http.ResponseWriter, r *http.Request, p *Pipeline) {
	name := r.URL.Query().Get("name")
	if name == "" {
		http.Error(w, "missing name", http.StatusBadRequest)
		return
	}
	qtype := dns.TypeA
	if t := r.URL.Query().Get("type"); t != "" {
		if n, err := strconv.ParseUint(t, 10, 16); err == nil {
			qtype = uint16(n)
		} else if v, ok := dns.StringToType[strings.ToUpper(t)]; ok {
			qtype = v
		} else {
			http.Error(w, "bad type", http.StatusBadRequest)
			return
		}
	}
	msg := new(dns.Msg)
	msg.SetQuestion(dns.Fqdn(name), qtype)
	msg.RecursionDesired = true
	if cd := r.URL.Query().Get("cd"); cd == "true" || cd == "1" {
		msg.CheckingDisabled = true
	}
	resp := p.handle(r.Context(), msg, protoDoH)
	if resp == nil {
		http.Error(w, "upstream failure", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", ctDNSJSON)
	w.Write(JSONFromMsg(resp))
}

// JSONFromMsg renders a Google JSON DoH response body.
func JSONFromMsg(resp *dns.Msg) []byte {
	type q struct {
		Name string `json:"name"`
		Type uint16 `json:"type"`
	}
	type a struct {
		Name string `json:"name"`
		Type uint16 `json:"type"`
		TTL  uint32 `json:"TTL"`
		Data string `json:"data"`
	}
	out := struct {
		Status   int  `json:"Status"`
		TC       bool `json:"TC"`
		RD       bool `json:"RD"`
		RA       bool `json:"RA"`
		AD       bool `json:"AD"`
		CD       bool `json:"CD"`
		Question []q  `json:"Question,omitempty"`
		Answer   []a  `json:"Answer,omitempty"`
	}{
		Status: resp.Rcode,
		TC:     resp.Truncated, RD: resp.RecursionDesired,
		RA: resp.RecursionAvailable, AD: resp.AuthenticatedData,
		CD: resp.CheckingDisabled,
	}
	for _, qq := range resp.Question {
		out.Question = append(out.Question, q{Name: strings.TrimSuffix(qq.Name, "."), Type: qq.Qtype})
	}
	for _, rr := range resp.Answer {
		v := rr.Header().Name
		out.Answer = append(out.Answer, a{
			Name: strings.TrimSuffix(v, "."),
			Type: rr.Header().Rrtype,
			TTL:  rr.Header().Ttl,
			Data: rrString(rr),
		})
	}
	b, _ := json.Marshal(out)
	return b
}

func rrString(rr dns.RR) string {
	switch v := rr.(type) {
	case *dns.A:
		return v.A.String()
	case *dns.AAAA:
		return v.AAAA.String()
	case *dns.CNAME:
		return strings.TrimSuffix(v.Target, ".")
	case *dns.NS:
		return strings.TrimSuffix(v.Ns, ".")
	case *dns.TXT:
		return strings.Join(v.Txt, "")
	case *dns.MX:
		return strconv.Itoa(int(v.Preference)) + " " + strings.TrimSuffix(v.Mx, ".")
	default:
		return rr.String()
	}
}
