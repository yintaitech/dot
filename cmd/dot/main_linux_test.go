//go:build linux

package main

import "testing"

func TestCommandRouteConsumesOptionValues(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--workspace", "status", "freeze", "--format", "json"}, "freeze"},
		{[]string{"--workspace", "diff", "freeze"}, "freeze"},
		{[]string{"--workspace", "log", "freeze"}, "freeze"},
		{[]string{"freeze", "--workspace", "status"}, "freeze"},
		{[]string{"--remote", "freeze", "log"}, "log"},
		{[]string{"--workspace", "--from", "diff"}, "observe"},
		{[]string{"diff", "--from", "log", "--to", "status"}, "detail"},
		{[]string{"result", "--remote", "--pending"}, "recovery"},
		{[]string{"--workspace", "result", "resolve", "--pending"}, "commit"},
		{[]string{"--workspace", "freeze"}, ""},
		{[]string{"--unknown", "freeze"}, ""},
	} {
		if got := commandRoute(tc.args); got != tc.want {
			t.Errorf("route %v = %q, want %q", tc.args, got, tc.want)
		}
	}
}
