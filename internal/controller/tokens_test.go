package controller

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"
)

func TestAppJWTSignedWithRS256(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	forms := map[string][]byte{
		"PKCS#1": pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}),
		"PKCS#8": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}),
	}
	const at = 1_900_000_000
	for name, keyPEM := range forms {
		t.Run(name, func(t *testing.T) {
			token, err := signAppJWT("101", keyPEM, at)
			if err != nil {
				t.Fatal(err)
			}
			parts := strings.Split(token, ".")
			if len(parts) != 3 {
				t.Fatalf("token %q", token)
			}
			head, _ := base64.RawURLEncoding.DecodeString(parts[0])
			body, _ := base64.RawURLEncoding.DecodeString(parts[1])
			if string(head) != `{"alg":"RS256","typ":"JWT"}` {
				t.Errorf("header %s", head)
			}
			if string(body) != `{"iat":1899999940,"exp":1900000540,"iss":"101"}` {
				t.Errorf("claims %s", body)
			}
			// RS256: RSASSA-PKCS1-v1_5 with SHA-256 over "header.claims", verified with the public key.
			sig, err := base64.RawURLEncoding.DecodeString(parts[2])
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
				t.Fatalf("verify: %v", err)
			}
			// Another key does not verify it.
			other, _ := rsa.GenerateKey(rand.Reader, 2048)
			if rsa.VerifyPKCS1v15(&other.PublicKey, crypto.SHA256, digest[:], sig) == nil {
				t.Error("verified with the wrong key")
			}
		})
	}
	if _, err := signAppJWT("101", []byte("not a key"), at); err == nil {
		t.Error("a file without a PEM block must fail")
	}
}

// The author route's token asks for Actions read only when the installation has it.
func TestAuthorTokenAsksForActionsReadOnlyWhenGranted(t *testing.T) {
	for _, c := range []struct {
		granted string
		want    bool
	}{{"", false}, {"read", true}, {"write", true}} {
		inst := installation{ID: 1}
		if c.granted != "" {
			inst.Permissions = map[string]string{"actions": c.granted, "issues": "write"}
		}
		perms, actions := authorTokenPerms(inst)
		if actions != c.want || (perms["actions"] == "read") != c.want || perms["checks"] != "read" || perms["issues"] != "write" {
			t.Errorf("granted %q: %v %v", c.granted, perms, actions)
		}
	}
}
