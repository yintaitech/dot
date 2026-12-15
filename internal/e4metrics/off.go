//go:build !e4measure

// Package e4metrics contains compile-time test-only measurement hooks.
// Standard builds inline these no-ops and do not create telemetry.
package e4metrics

type Span struct{}

func Start(string) Span       { return Span{} }
func (Span) Done()            {}
func Count(string, uint64)    {}
func Row(string, [][]byte)    {}
func Frame(string, byte, int) {}
func Finish(int)              {}
