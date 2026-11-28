package config

import "testing"

func TestServerConfigurationRejectsMissingSecretsAndPublicHealth(t *testing.T) {
	if _, err := LoadServer(); err == nil {
		t.Fatal("accepted missing key paths")
	}
	t.Setenv("JAMKIT_TLS_CERT_FILE", "cert.pem")
	t.Setenv("JAMKIT_TLS_KEY_FILE", "key.pem")
	t.Setenv("JAMKIT_JWT_PUBLIC_KEY_FILE", "jwt.pub")
	c, err := LoadServer()
	if err != nil {
		t.Fatal(err)
	}
	if c.GRPCListen != "127.0.0.1:7443" || c.HealthListen != "127.0.0.1:8081" {
		t.Fatalf("defaults: %+v", c)
	}
	t.Setenv("JAMKIT_HEALTH_LISTEN", "0.0.0.0:8081")
	if _, err := LoadServer(); err == nil {
		t.Fatal("accepted public health endpoint")
	}
}
