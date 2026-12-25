package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

// testPipeline builds a pipeline with only a default
// upstream: the "proxy" route falls back to it (see
// TestMatchedGroupWithoutUpstreamFallsBackToDefault), so
// proxy.example. queries still get answered.
func testPipeline(t *testing.T) *Pipeline {
	t.Helper()
	return newPipeline(t, nil, &mockUp{rcode: dns.RcodeSuccess})
}

func TestRFC8484POST(t *testing.T) {
	p := testPipeline(t)
	h := DohHandler(p)
	m := new(dns.Msg)
	m.SetQuestion("proxy.example.", dns.TypeA)
	wire, _ := m.Pack()
	req := httptest.NewRequest("POST", "/dns-query", bytes.NewReader(wire))
	req.Header.Set("Content-Type", "application/dns-message")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	resp := new(dns.Msg)
	if err := resp.Unpack(rec.Body.Bytes()); err != nil {
		t.Fatal(err)
	}
	if resp.Rcode != dns.RcodeSuccess || len(resp.Answer) == 0 {
		t.Fatalf("bad response %+v", resp)
	}
}

func TestRFC8484GET(t *testing.T) {
	p := testPipeline(t)
	m := new(dns.Msg)
	m.SetQuestion("proxy.example.", dns.TypeA)
	wire, _ := m.Pack()
	url := "/dns-query?dns=" + base64.RawURLEncoding.EncodeToString(wire)
	req := httptest.NewRequest("GET", url, nil)
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/dns-message" {
		t.Fatalf("status %d ct %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestGoogleJSON(t *testing.T) {
	p := testPipeline(t)
	req := httptest.NewRequest("GET", "/resolve?name=proxy.example&type=A", nil)
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/dns-json" {
		t.Fatalf("content type %q, want application/dns-json", ct)
	}
	var j map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	if j["Status"].(float64) != 0 {
		t.Fatalf("Status != 0: %v", j["Status"])
	}
	ans, _ := j["Answer"].([]any)
	if len(ans) == 0 {
		t.Fatal("no answers")
	}
	first := ans[0].(map[string]any)
	if first["name"] != "proxy.example" {
		t.Fatalf("answer name = %v, want proxy.example (no trailing dot)", first["name"])
	}
	if first["data"] != "9.9.9.9" {
		t.Fatalf("answer data = %v, want 9.9.9.9", first["data"])
	}
	if first["type"].(float64) != float64(dns.TypeA) {
		t.Fatalf("answer type = %v, want %d", first["type"], dns.TypeA)
	}
}

func TestJSONOnDNSQueryViaAccept(t *testing.T) {
	// JSON negotiation on /dns-query when Accept is dns-json.
	p := testPipeline(t)
	req := httptest.NewRequest("GET", "/dns-query?name=proxy.example&type=A", nil)
	req.Header.Set("Accept", "application/dns-json")
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/dns-json" {
		t.Fatalf("status %d ct %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	var j map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	if j["Status"].(float64) != 0 {
		t.Fatalf("Status = %v", j["Status"])
	}
}

func TestUnsupportedContentType415(t *testing.T) {
	p := testPipeline(t)
	req := httptest.NewRequest("POST", "/dns-query", strings.NewReader("x"))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestBadMessage400(t *testing.T) {
	p := testPipeline(t)
	req := httptest.NewRequest("POST", "/dns-query", strings.NewReader("garbage"))
	req.Header.Set("Content-Type", "application/dns-message")
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestWrongMethod405WithAllow(t *testing.T) {
	p := testPipeline(t)
	req := httptest.NewRequest("DELETE", "/dns-query", nil)
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, POST" {
		t.Fatalf("Allow = %q, want %q", allow, "GET, POST")
	}
}

func TestBadDNSParam400(t *testing.T) {
	p := testPipeline(t)
	req := httptest.NewRequest("GET", "/dns-query?dns=!!!not-base64!!!", nil)
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", rec.Code)
	}
}

func TestJSONMissingName400(t *testing.T) {
	p := testPipeline(t)
	req := httptest.NewRequest("GET", "/resolve?type=A", nil)
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", rec.Code)
	}
}

func TestJSONBadType400(t *testing.T) {
	p := testPipeline(t)
	req := httptest.NewRequest("GET", "/resolve?name=proxy.example&type=NOTATYPE", nil)
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", rec.Code)
	}
}

func TestJSONNumericAndNamedTypes(t *testing.T) {
	p := testPipeline(t)
	for _, tt := range []struct {
		typ  string
		want uint16
	}{
		{"28", dns.TypeAAAA},
		{"AAAA", dns.TypeAAAA},
		{"cname", dns.TypeCNAME},
	} {
		req := httptest.NewRequest("GET", "/resolve?name=proxy.example&type="+tt.typ, nil)
		rec := httptest.NewRecorder()
		DohHandler(p).ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("type %q: status %d", tt.typ, rec.Code)
		}
		var j struct {
			Question []struct {
				Type uint16 `json:"type"`
			} `json:"Question"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil {
			t.Fatal(err)
		}
		if len(j.Question) != 1 || j.Question[0].Type != tt.want {
			t.Fatalf("type %q: question %+v, want qtype %d", tt.typ, j.Question, tt.want)
		}
	}
}

func TestNilUpstreamResponse502(t *testing.T) {
	// A wire message that unpacks but has no questions
	// makes Handle return nil; the handler must answer 502.
	p := testPipeline(t)
	wire, _ := new(dns.Msg).Pack()
	req := httptest.NewRequest("POST", "/dns-query", bytes.NewReader(wire))
	req.Header.Set("Content-Type", "application/dns-message")
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", rec.Code)
	}
}

func TestDoHProtoLabelRecorded(t *testing.T) {
	// DoH queries must be attributed to proto "doh",
	// not to the pipeline's default ("udp").
	p := testPipeline(t)
	req := httptest.NewRequest("GET", "/resolve?name=proto.example&type=A", nil)
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	snap := p.Stats().Snapshot()
	if len(snap.LastQueries) != 1 {
		t.Fatalf("lastQueries = %+v, want 1 entry", snap.LastQueries)
	}
	if q := snap.LastQueries[0]; q.Proto != "doh" {
		t.Fatalf("proto = %q, want \"doh\"", q.Proto)
	}
	if p.Proto != "" {
		t.Fatalf("Pipeline.Proto = %q, want untouched empty", p.Proto)
	}
}

func TestStatusPage(t *testing.T) {
	p := testPipeline(t)
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "local-doh") {
		t.Fatal("status page missing title")
	}
	req = httptest.NewRequest("GET", "/nope", nil)
	rec = httptest.NewRecorder()
	DohHandler(p).ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown path status %d, want 404", rec.Code)
	}
}
