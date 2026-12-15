//go:build linux

package main

import "testing"

func TestCloneArgs(t *testing.T) {
	o, e := parseCloneArgs([]string{"--format", "json", "clone", "fixture:customers", "clone"})
	if e != nil || o.Profile != "fixture" || o.Name != "customers" || o.Format != "json" {
		t.Fatal(o, e)
	}
	for _, a := range [][]string{{"clone", "fixture:repo/customer", "x"}, {"clone", "fixture:repo", "../x"}, {"clone", "fixture:repo"}, {"clone", "fixture:repo", "x", "y"}, {"clone", "fixture:repo", "x", "--remote", "other"}} {
		if _, e := parseCloneArgs(a); e == nil {
			t.Fatal("accepted", a)
		}
	}
	if commandRoute([]string{"--workspace", "clone", "update"}) != "checkout" || commandRoute([]string{"clone", "fixture:repo", "update"}) != "clone" {
		t.Fatal("command route")
	}
	o2, e := parseCheckoutArgs([]string{"update", "--refresh"})
	if e != nil || !o2.Refresh {
		t.Fatal(o2, e)
	}
}
