package apm

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func clientTestCertificates(t *testing.T) ([]tls.Certificate, *x509.CertPool) {
	t.Helper()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	certs := []tls.Certificate{}
	for i, key := range []interface{}{rsaKey, ecKey} {
		template := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: "local TLS compatibility test"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		var public interface{}
		switch k := key.(type) {
		case *rsa.PrivateKey:
			public = &k.PublicKey
		case *ecdsa.PrivateKey:
			public = &k.PublicKey
		}
		der, err := x509.CreateCertificate(rand.Reader, template, template, public, key)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		pool.AddCert(leaf)
		certs = append(certs, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf})
	}
	return certs, pool
}

func checkClientHandshake(t *testing.T, config *tls.Config, pool *x509.CertPool) {
	t.Helper()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	server.TLS = config
	server.StartTLS()
	defer server.Close()
	client := NewClient(false)
	transport := client.Transport.(*http.Transport)
	transport.TLSClientConfig.RootCAs = pool
	defer transport.CloseIdleConnections()
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatal(response.Status)
	}
	if config.MinVersion == config.MaxVersion && response.TLS.Version != config.MinVersion {
		t.Fatalf("negotiated %x, want %x", response.TLS.Version, config.MinVersion)
	}
	if len(config.CipherSuites) == 1 && response.TLS.CipherSuite != config.CipherSuites[0] {
		t.Fatalf("wrong cipher %x", response.TLS.CipherSuite)
	}
}

func TestClientPreservesGo112TLSOptions(t *testing.T) {
	certs, pool := clientTestCertificates(t)
	// Independent wire-ID fixture from Go 1.12 cipher_suites.go: every suite
	// without suiteDefaultOff. In particular, do not add RC4 or CBC-SHA256.
	old := []uint16{0xcca8, 0xcca9, 0xc02f, 0xc02b, 0xc030, 0xc02c, 0xc013, 0xc009, 0xc014, 0xc00a, 0x009c, 0x009d, 0x002f, 0x0035, 0xc012, 0x000a}
	for _, id := range old {
		t.Run(tls.CipherSuiteName(id), func(t *testing.T) {
			checkClientHandshake(t, &tls.Config{Certificates: certs, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{id}}, pool)
		})
	}
	for _, version := range []uint16{tls.VersionTLS10, tls.VersionTLS11, tls.VersionTLS13} {
		t.Run(tls.VersionName(version), func(t *testing.T) {
			checkClientHandshake(t, &tls.Config{Certificates: certs, MinVersion: version, MaxVersion: version}, pool)
		})
	}
	for _, group := range []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521} {
		t.Run(group.String(), func(t *testing.T) {
			checkClientHandshake(t, &tls.Config{Certificates: certs, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12, CurvePreferences: []tls.CurveID{group}, CipherSuites: []uint16{tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256}}, pool)
		})
	}
	for _, signature := range []tls.SignatureScheme{tls.PKCS1WithSHA1, tls.ECDSAWithSHA1} {
		t.Run(signature.String(), func(t *testing.T) {
			index := 0
			cipher := uint16(tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256)
			if signature == tls.ECDSAWithSHA1 {
				index = 1
				cipher = tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256
			}
			cert := certs[index]
			cert.SupportedSignatureAlgorithms = []tls.SignatureScheme{signature}
			checkClientHandshake(t, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{cipher}}, pool)
		})
	}
}

func TestClientKeepsCertificateVerification(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	client := NewClient(false)
	defer client.Transport.(*http.Transport).CloseIdleConnections()
	if response, err := client.Get(server.URL); err == nil {
		response.Body.Close()
		t.Fatal("untrusted certificate was accepted")
	}
}

func TestClientHybridOptOut(t *testing.T) {
	if mode := os.Getenv("TRACE_TEST_TLS_MODE"); mode != "" {
		certs, pool := clientTestCertificates(t)
		hellos := make(chan []tls.CurveID, 1)
		config := &tls.Config{Certificates: certs, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13}
		if mode == "enabled" {
			// A successful request requires a real hybrid handshake, not just
			// adding the group to a list that the client cannot negotiate.
			config.CurvePreferences = []tls.CurveID{tls.X25519MLKEM768}
		}
		config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			hellos <- append([]tls.CurveID(nil), hello.SupportedCurves...)
			return nil, nil
		}
		checkClientHandshake(t, config, pool)
		found := false
		for _, group := range <-hellos {
			found = found || group == tls.X25519MLKEM768
		}
		if found != (mode == "enabled") {
			t.Fatalf("mode %s: hybrid offered=%v", mode, found)
		}
		return
	}
	for _, mode := range []string{"default", "disabled", "enabled"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestClientHybridOptOut$")
			for _, env := range os.Environ() {
				if !strings.HasPrefix(env, "GODEBUG=") && !strings.HasPrefix(env, "TRACE_TEST_TLS_MODE=") {
					cmd.Env = append(cmd.Env, env)
				}
			}
			cmd.Env = append(cmd.Env, "TRACE_TEST_TLS_MODE="+mode)
			if mode != "default" {
				value := "0"
				if mode == "enabled" {
					value = "1"
				}
				cmd.Env = append(cmd.Env, "GODEBUG=tlsmlkem="+value)
			}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}
