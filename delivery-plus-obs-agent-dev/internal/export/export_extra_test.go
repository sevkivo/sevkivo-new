package export

// Added during verification (see VERIFICATION_REPORT.md). These tests were
// written without a Go toolchain and have not been compiled or run yet.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/config"
	"github.com/delivery-plus/obs-agent/internal/model"
)

// testCA is a throwaway CA for TLS tests.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newTestCA(t *testing.T, cn string) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(crand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCA{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// issue returns a PEM certificate and key signed by the CA. Server
// certificates are valid for 127.0.0.1 and localhost.
func (ca *testCA) issue(t *testing.T, cn string, server bool) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	if server {
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		tmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		tmpl.DNSNames = []string{"localhost"}
	} else {
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	der, err := x509.CreateCertificate(crand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func writeFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMTLSClientCertAndTokenRotation(t *testing.T) {
	ca := newTestCA(t, "test-ca")
	srvCertPEM, srvKeyPEM := ca.issue(t, "collector", true)
	srvCert, err := tls.X509KeyPair(srvCertPEM, srvKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)

	var mu sync.Mutex
	var peerCN, auth string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth = r.Header.Get("Authorization")
		if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
			peerCN = r.TLS.PeerCertificates[0].Subject.CommonName
		}
	}))
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{srvCert},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS12,
	}
	srv.StartTLS()
	defer srv.Close()

	dir := t.TempDir()
	caFile := writeFile(t, dir, "ca.pem", ca.pem)
	clientCertPEM, clientKeyPEM := ca.issue(t, "obs-agent", false)
	certFile := writeFile(t, dir, "client.pem", clientCertPEM)
	keyFile := writeFile(t, dir, "client.key", clientKeyPEM)
	tokFile := writeFile(t, dir, "token", []byte("token-one\n"))

	cfg := config.OTLP{
		Endpoint:  srv.URL,
		CAFile:    caFile,
		CertFile:  certFile,
		KeyFile:   keyFile,
		TokenFile: tokFile,
		Gzip:      true,
		Timeout:   5 * time.Second,
	}
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	recs := []model.Record{rec("a", "hello")}
	if err := e.ExportLogs(context.Background(), recs); err != nil {
		t.Fatalf("mTLS export failed: %v", err)
	}
	mu.Lock()
	gotCN, gotAuth := peerCN, auth
	mu.Unlock()
	if gotCN != "obs-agent" || gotAuth != "Bearer token-one" {
		t.Errorf("server saw client CN %q and Authorization %q", gotCN, gotAuth)
	}

	// Rotate the token file (different size, newer mtime): the next request
	// must carry the new token without restarting the exporter.
	if err := os.WriteFile(tokFile, []byte("token-two-is-longer"), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(tokFile, future, future); err != nil {
		t.Fatal(err)
	}
	if err := e.ExportLogs(context.Background(), recs); err != nil {
		t.Fatalf("export after token rotation failed: %v", err)
	}
	mu.Lock()
	gotAuth = auth
	mu.Unlock()
	if gotAuth != "Bearer token-two-is-longer" {
		t.Errorf("Authorization after rotation = %q", gotAuth)
	}
}

func TestMTLSRejectsMissingClientCertAndUntrustedServer(t *testing.T) {
	ca := newTestCA(t, "test-ca")
	srvCertPEM, srvKeyPEM := ca.issue(t, "collector", true)
	srvCert, err := tls.X509KeyPair(srvCertPEM, srvKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)

	var hits atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{srvCert},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS12,
	}
	srv.StartTLS()
	defer srv.Close()

	dir := t.TempDir()
	caFile := writeFile(t, dir, "ca.pem", ca.pem)

	// Trusts the server CA but presents no client certificate.
	noCert, err := New(config.OTLP{Endpoint: srv.URL, CAFile: caFile, Gzip: false, Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer noCert.Close()
	err = noCert.ExportLogs(context.Background(), []model.Record{rec("a", "x")})
	if err == nil {
		t.Fatal("export without a client certificate must fail")
	}
	var se *StatusError
	if errors.As(err, &se) {
		t.Errorf("expected a TLS-level failure, got HTTP status %d", se.Code)
	}

	// Presents a valid client certificate but does not trust the server's CA.
	other := newTestCA(t, "other-ca")
	otherCAFile := writeFile(t, dir, "other-ca.pem", other.pem)
	clientCertPEM, clientKeyPEM := ca.issue(t, "obs-agent", false)
	certFile := writeFile(t, dir, "client.pem", clientCertPEM)
	keyFile := writeFile(t, dir, "client.key", clientKeyPEM)
	wrongCA, err := New(config.OTLP{Endpoint: srv.URL, CAFile: otherCAFile, CertFile: certFile, KeyFile: keyFile, Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer wrongCA.Close()
	if err := wrongCA.ExportLogs(context.Background(), []model.Record{rec("a", "x")}); err == nil {
		t.Fatal("export must fail when the server certificate is not trusted")
	}

	if n := hits.Load(); n != 0 {
		t.Errorf("handler was reached %d times; failed handshakes must never reach it", n)
	}
}

func TestRetryAfterHeaderForms(t *testing.T) {
	var header atomic.Value // string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", header.Load().(string))
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	e, err := New(testCfg(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	retryAfter := func() time.Duration {
		t.Helper()
		err := e.ExportLogs(context.Background(), []model.Record{rec("a", "x")})
		var se *StatusError
		if !errors.As(err, &se) || se.Code != http.StatusTooManyRequests {
			t.Fatalf("err = %v, want a 429 StatusError", err)
		}
		return se.RetryAfter
	}

	header.Store("7")
	if got := retryAfter(); got != 7*time.Second {
		t.Errorf("delta-seconds form: RetryAfter = %v, want 7s", got)
	}

	header.Store(time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat))
	if got := retryAfter(); got < 20*time.Second || got > 31*time.Second {
		t.Errorf("HTTP-date form: RetryAfter = %v, want about 30s", got)
	}

	header.Store("garbage")
	if got := retryAfter(); got != 0 {
		t.Errorf("unparseable form: RetryAfter = %v, want 0", got)
	}
}

func TestRetryWaitsForRetryAfterButIsCappedByMaxBackoff(t *testing.T) {
	// Retry-After longer than the computed backoff wins...
	p := config.Delivery{RetryInitial: time.Millisecond, RetryMaxBackoff: time.Second, RetryMax: 1}
	calls := 0
	var waited time.Duration
	start := time.Now()
	err := Retry(context.Background(), p,
		func() error {
			calls++
			return &StatusError{Code: http.StatusTooManyRequests, RetryAfter: 80 * time.Millisecond}
		},
		func(_ int, _ error, w time.Duration) { waited = w })
	elapsed := time.Since(start)
	if err == nil || calls != 2 {
		t.Fatalf("err=%v calls=%d, want the error after first attempt + 1 retry", err, calls)
	}
	if waited < 80*time.Millisecond || elapsed < 80*time.Millisecond {
		t.Errorf("waited %v (elapsed %v), want at least the 80ms Retry-After", waited, elapsed)
	}

	// ...but never exceeds RetryMaxBackoff.
	p.RetryMaxBackoff = 20 * time.Millisecond
	waited = 0
	_ = Retry(context.Background(), p,
		func() error {
			return &StatusError{Code: http.StatusTooManyRequests, RetryAfter: 10 * time.Second}
		},
		func(_ int, _ error, w time.Duration) { waited = w })
	if waited != 20*time.Millisecond {
		t.Errorf("wait = %v, want it capped at RetryMaxBackoff (20ms)", waited)
	}
}

func TestEncodeLogsOTLPShape(t *testing.T) {
	// int64 fields are JSON strings and IDs are lowercase hex, per the OTLP/JSON spec.
	r := rec("svc", "body")
	r.SpanID = "00f067aa0ba902b7"
	b, err := EncodeLogs([]model.Record{r})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		`"timeUnixNano":"10000000005"`,
		`"observedTimeUnixNano":"11000000000"`,
		`"traceId":"0af7651916cd43dd8448eb211c80319c"`,
		`"spanId":"00f067aa0ba902b7"`,
		`"severityNumber":13`,
		`"body":{"stringValue":"body"}`,
		`"scope":{"name":"delivery-plus/obs-agent"}`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("payload is missing %s\n%s", want, s)
		}
	}
}
