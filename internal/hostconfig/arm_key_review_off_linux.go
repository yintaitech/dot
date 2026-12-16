//go:build linux && !dot_arm_key_review_fixture

package hostconfig

// In the production binary this is a no-op that the compiler inlines. There
// is no fault selector, environment input, or process control in this build.
func armKeyReviewHook(string) error { return nil }
