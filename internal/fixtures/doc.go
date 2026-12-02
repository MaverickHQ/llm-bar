// Package fixtures has no code. Its tests check hand-written files that no
// other package of the contract reads against the real types that will read
// them (seam S1-0):
//   - the Messages API responses in testdata/anthropic/ (task 1.5);
//   - the example app, apps/travel-bar/llm-bar.toml, as TOML, and its policy in
//     kit.PolicyEnv() (task 1.6).
package fixtures
