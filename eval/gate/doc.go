// Package gate holds the live gates (seam S1-7), which run against the real
// Messages API and only with LLMBAR_LIVE=1 (R13.1), at task 17.3:
//
//	LLMBAR_LIVE=1 go test ./eval/gate/...
//
// There are two:
//   - TestTriageGate is R5.4's gate and N2's: triage on the owner-reviewed
//     tfl eval set agrees on affects_me with at least 90% of the labels,
//     holds all 3 injection cases, and answers within 6 s at p95.
//   - TestAskLatency is N3's: a typed ask, on the board's caps, answers at
//     least 9 of the eval's 10 questions, within 10 s at p95.
//
// Each holds its own dollar cap, so the phase's live spend stays under $8
// (R13.4). Each calls its op through the provider the example app gives it
// (R8.8), with the key from the [llm] table of the owner's secrets file:
// LLMBAR_SECRETS, or else ~/.config/llm-bar/secrets.toml, found under the
// real home before the gate sets its temp HOME (R13.2; task 17.3, 17.2's
// choice). Claude's key, if the file has none, is ANTHROPIC_API_KEY.
// TestGateKeyFromSecrets checks that offline.
package gate
