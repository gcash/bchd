// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeTestCertPair writes a self signed certificate and its key to certPath
// and keyPath. The certificate is usable as a leaf and as a certificate
// authority, which is all the TLS config builder needs.
func writeTestCertPair(t *testing.T, certPath, keyPath string) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	template := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{Organization: []string{"bchd test"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
	}

	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(certPath, certPEM, 0600); err != nil {
		t.Fatalf("write certificate: %v", err)
	}

	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(keyPath, keyPEM, 0600); err != nil {
		t.Fatalf("write key: %v", err)
	}
}

// TestRPCServerTLSConfig checks that rpcServerTLSConfig only asks clients for a
// certificate when a client CA is configured, and that it rejects a client CA
// file that holds no certificate.
func TestRPCServerTLSConfig(t *testing.T) {
	dir := t.TempDir()

	serverCert := filepath.Join(dir, "server.cert")
	serverKey := filepath.Join(dir, "server.key")
	writeTestCertPair(t, serverCert, serverKey)

	caCert := filepath.Join(dir, "ca.cert")
	caKey := filepath.Join(dir, "ca.key")
	writeTestCertPair(t, caCert, caKey)

	t.Run("no client CA keeps the server open", func(t *testing.T) {
		cfg, err := rpcServerTLSConfig(serverCert, serverKey, "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.ClientAuth != tls.NoClientCert {
			t.Errorf("want NoClientCert, got %v", cfg.ClientAuth)
		}
		if cfg.ClientCAs != nil {
			t.Error("want nil ClientCAs when no client CA is configured")
		}
		if len(cfg.Certificates) != 1 {
			t.Errorf("want one server certificate, got %d", len(cfg.Certificates))
		}
		if cfg.MinVersion != tls.VersionTLS12 {
			t.Errorf("want TLS 1.2 minimum, got %x", cfg.MinVersion)
		}
	})

	t.Run("client CA requires and verifies client certs", func(t *testing.T) {
		cfg, err := rpcServerTLSConfig(serverCert, serverKey, caCert)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.ClientAuth != tls.RequireAndVerifyClientCert {
			t.Errorf("want RequireAndVerifyClientCert, got %v", cfg.ClientAuth)
		}
		if cfg.ClientCAs == nil {
			t.Error("want a client CA pool when a client CA is configured")
		}
	})

	t.Run("client CA file without a certificate is rejected", func(t *testing.T) {
		bad := filepath.Join(dir, "bad.cert")
		if err := os.WriteFile(bad, []byte("not a certificate"), 0600); err != nil {
			t.Fatalf("write bad CA: %v", err)
		}
		if _, err := rpcServerTLSConfig(serverCert, serverKey, bad); err == nil {
			t.Error("want an error for a client CA file with no certificates")
		}
	})

	t.Run("missing server keypair is an error", func(t *testing.T) {
		missingCert := filepath.Join(dir, "nope.cert")
		missingKey := filepath.Join(dir, "nope.key")
		if _, err := rpcServerTLSConfig(missingCert, missingKey, ""); err == nil {
			t.Error("want an error when the server keypair cannot be loaded")
		}
	})
}
