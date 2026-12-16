//go:build linux

package hostconfig

import (
	"crypto/tls"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestARMBindingRejectsDifferentEndpointBeforeConnect(t *testing.T) {
	b := ARMBinding{Host: "authority-db", Port: 5432, Database: "dot"}
	good := pgx.ConnConfig{}
	good.Host, good.Port, good.Database = b.Host, b.Port, b.Database
	good.TLSConfig = &tls.Config{ServerName: b.Host, MinVersion: tls.VersionTLS12}
	if e := b.verifyConfig(&good); e != nil {
		t.Fatal(e)
	}
	for _, change := range []func(*pgx.ConnConfig){
		func(c *pgx.ConnConfig) { c.Host = "unexpected" },
		func(c *pgx.ConnConfig) { c.Port++ },
		func(c *pgx.ConnConfig) { c.Database = "other" },
		func(c *pgx.ConnConfig) { c.TLSConfig.ServerName = "unexpected" },
		func(c *pgx.ConnConfig) { c.TLSConfig.InsecureSkipVerify = true },
		func(c *pgx.ConnConfig) { c.TLSConfig = nil },
	} {
		bad := good
		bad.TLSConfig = good.TLSConfig.Clone()
		change(&bad)
		if e := b.verifyConfig(&bad); e == nil {
			t.Fatal("invalid endpoint allowed")
		}
	}
}
