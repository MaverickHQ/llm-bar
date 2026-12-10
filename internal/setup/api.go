package setup

import "time"

// The page's API as phase 3 adds it (design §The page's API, added to phase
// 2's): each route's request and answer, as JSON. The foundation (1.3) set
// them down with a stub per route that answers 501; each route's lane builds
// its handler, in the file it owns (design §Lanes), on these types. Phase 2's
// own types (state.go, session.go, save.go) stay beside their handlers.
//
// Every /api/ route needs the cookie (and, from 1.3a, the X-LLMBar-Key
// header: D53). Every POST needs the page's Origin, takes JSON only, and
// takes a key or a password nowhere but its body (R12.4). No answer holds a
// key, any part of one, or a Wi-Fi password (D40, N7).

// SetupAnswer is GET /api/setup's (D38, D39; lane page, steps.go): each
// station's state, worked out on every call from the files, doctor's
// report, the last pairing and serve's status. The page keeps none.
type SetupAnswer struct {
	// FirstRun is true when there's no profile, no key and no paired bar:
	// the page opens on the Setup line, otherwise on Manage (D38).
	FirstRun bool      `json:"first_run"`
	Stations []Station `json:"stations"`
}

// A Station is one station of the Setup line, in the line's order: mac, tfl,
// ai, stops, lines, look, flash, wifi, pair, firewall (only while doctor's
// firewall check fails), login, board (D39, the mockup's STATIONS).
type Station struct {
	ID string `json:"id"`
	// State is StationDone, StationNeedsYou or StationToDo. Which station
	// is "now" is the page's choice (steps.mjs), not the server's.
	State string `json:"state"`
	// Facts are what the station shows of its state, such as the shipped
	// firmware's version or the paired bar's name. Never a secret.
	Facts map[string]any `json:"facts,omitempty"`
}

// A station's states (D44's rail): done, needs you (an orange interchange),
// to do.
const (
	StationDone     = "done"
	StationNeedsYou = "needs_you"
	StationToDo     = "to_do"
)

// DoctorReport is GET /api/doctor's and POST /api/doctor/live's: llm-bar
// doctor --json's report, as design §llm-bar doctor --json gives it (R2;
// lane mac, doctor.go). A report of internal/doctor's with the same fields
// converts to it.
type DoctorReport struct {
	OK     bool          `json:"ok"`
	Checks []DoctorCheck `json:"checks"`
}

// A DoctorCheck is one of doctor's checks. ID is one of folder, host_key,
// app, profile, secrets_mode, key:<name>, port, firewall, login, serve,
// bar:<name> and firmware:<name>.
type DoctorCheck struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	// Fix says, in plain words, what to do when the check fails.
	Fix string `json:"fix,omitempty"`
}

// KeysAnswer is GET /api/keys's: each key the app uses (D40; lane keys,
// keys.go).
type KeysAnswer struct {
	Keys []KeyStatus `json:"keys"`
}

// A KeyStatus is one key's state, never its value nor any part of it (D40).
// It's also POST /api/keys/set's and /api/keys/remove's answer.
type KeyStatus struct {
	// Name is the key's name, as `llm-bar key set <name>` takes it: tfl,
	// or a provider's.
	Name string `json:"name"`
	// For says what uses it: a pack's source, or a provider's ops. A key
	// no op uses is unused, not missing (D43).
	For string `json:"for"`
	// State is "set" or "not_set".
	State string `json:"state"`
	// Where it's kept: the secrets file and its table and key, or the
	// environment's variable.
	Where    string     `json:"where"`
	SetAt    *time.Time `json:"set_at,omitempty"`
	TestedAt *time.Time `json:"tested_at,omitempty"`
	// Result is the last test's: works, refused or unreachable.
	Result string `json:"result,omitempty"`
	// FromEnv is true for an `env:` key: the page can't set it (R6.5).
	FromEnv bool `json:"from_env"`
}

// KeySetRequest is POST /api/keys/set's body (D40): the only way a key
// enters the page. It's read once and dropped, and never logged.
type KeySetRequest struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// KeyRequest is POST /api/keys/test's and /api/keys/remove's body.
type KeyRequest struct {
	Name string `json:"name"`
}

// KeyTestAnswer is POST /api/keys/test's: one call to the key's service.
type KeyTestAnswer struct {
	// Result is works, refused or unreachable.
	Result string `json:"result"`
	// Status is the service's HTTP status, when it answered.
	Status int    `json:"status,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// ModelsAnswer is GET /api/models's (D41; lane ai, models.go): per
// provider, the tested models in models.toml.
type ModelsAnswer struct {
	Providers []ProviderModels `json:"providers"`
}

// ProviderModels is one provider's tested models. A provider with none is
// listed with an empty list, so the page can say so.
type ProviderModels struct {
	Provider string `json:"provider"`
	// Accepted is true when the profile's [llm] accepted holds its terms
	// (R7.5): until then, it gets no call.
	Accepted bool          `json:"accepted"`
	Models   []TestedModel `json:"models"`
}

// A TestedModel is one [[model]] of models.toml, with its gates, its
// prices and a month's estimate (D41).
type TestedModel struct {
	ID             string  `json:"id"`
	Effort         string  `json:"effort,omitempty"`
	Tested         string  `json:"tested"`
	Agreement      float64 `json:"agreement"`
	Beep           float64 `json:"beep"`
	InjectionsHeld int     `json:"injections_held"`
	TriageP95S     float64 `json:"triage_p95_s"`
	AskP95S        float64 `json:"ask_p95_s"`
	USDInPerMTok   float64 `json:"usd_in_per_mtok"`
	USDOutPerMTok  float64 `json:"usd_out_per_mtok"`
	// MonthUSD is D41's estimate for [usage]'s typical month.
	MonthUSD float64 `json:"month_usd"`
}

// ModelTestRequest is POST /api/models/test's body: one content-free call
// to the model (R7.4).
type ModelTestRequest struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// ModelTestAnswer is POST /api/models/test's.
type ModelTestAnswer struct {
	// Result is works, refused (the key), no_access (the model),
	// unreachable, terms (accept the terms first: no call was made), or
	// no_key (the provider's key isn't set: no call was made).
	Result    string `json:"result"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Status    int    `json:"status,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// PortsAnswer is GET /api/ports's: the Mac's USB serial ports (lane pair,
// pair.go).
type PortsAnswer struct {
	Ports []Port `json:"ports"`
}

// A Port is one USB serial port, such as /dev/cu.usbmodem101.
type Port struct {
	Path string `json:"path"`
}

// WifiCheckRequest is POST /api/wifi/check's body: names only, never a
// password (R4.1; lane pair, wifi.go).
type WifiCheckRequest struct {
	SSIDs []string `json:"ssids"`
}

// WifiCheckAnswer is POST /api/wifi/check's: the near misses against the
// Mac's saved networks.
type WifiCheckAnswer struct {
	NearMisses []NearMiss `json:"near_misses"`
}

// A NearMiss is a name given that's close to a saved network's, as
// internal/link/provision's NearMiss.
type NearMiss struct {
	Given string `json:"given"`
	Known string `json:"known"`
}

// PairRequest is POST /api/pair's body (D46; lane pair, pair.go): it opens
// the port and sends the offer. Again is for a bar devices.toml already
// holds, as provision --pair-again (ADR 0020's decision 6). Host, if given,
// is the host the bar calls this Mac at, for this pairing only, in place of
// <LocalHostName>.local, for a Mac whose name the bar refuses (phase 6's
// R4.4 to R4.6, D81).
type PairRequest struct {
	Port  string `json:"port"`
	Name  string `json:"name"`
	Again bool   `json:"again,omitempty"`
	Host  string `json:"host,omitempty"`
}

// HostRefused is the Pair station's host_refused fact (phase 6's R4.1,
// D81): the Mac's name makes a host, <name>.local, that the bar refuses.
// Case is "length" for a name over 58 bytes (maxMacName), with Bytes its length;
// "form" for one with a character outside letters, digits and hyphens, or no
// local hostname at all.
type HostRefused struct {
	Case  string `json:"case"`
	Bytes int    `json:"bytes,omitempty"`
}

// PairAnswer is POST /api/pair's, once the bar has the offer: both full
// fingerprints, for the person to match with the bar's screen.
type PairAnswer struct {
	Name            string `json:"name"`
	HostName        string `json:"host_name"`
	HostFingerprint string `json:"host_fingerprint"`
	BarFingerprint  string `json:"bar_fingerprint"`
}

// PairConfirmRequest is POST /api/pair/confirm's body: the bar's
// fingerprint the person matched, and the networks. It waits for BOOT, then
// sends prov_set (R5.1).
type PairConfirmRequest struct {
	Fingerprint string        `json:"fingerprint"`
	Wifi        []WifiNetwork `json:"wifi"`
}

// A WifiNetwork is one network for the bar. Its password goes to the bar
// over USB, in memory only, and nowhere else (R4.4, N7).
type WifiNetwork struct {
	SSID     string `json:"ssid"`
	Password string `json:"password"`
}

// PairResult is POST /api/pair/confirm's and /api/pair/cancel's: the bar's
// result.
type PairResult struct {
	// Result is ok, cancelled, timeout, invalid, busy or storage, as the
	// bar's prov_result says, or no_boot when BOOT wasn't held in time.
	Result string `json:"result"`
	Detail string `json:"detail,omitempty"`
}

// JoinAnswer is POST /api/pair/join's (R5.3; lane pair, join.go): how the
// bar's join went, from its USB log.
type JoinAnswer struct {
	// Result is joined, refused (the password) or not_seen (the network).
	Result string `json:"result"`
	Detail string `json:"detail"`
	// ChangeWifi offers "Change the Wi-Fi networks": every answer but
	// joined.
	ChangeWifi bool `json:"change_wifi"`
}

// DevicesAnswer is GET /api/devices's (R10; lane pair, devices.go): the
// paired bars.
type DevicesAnswer struct {
	Devices []Device `json:"devices"`
}

// A Device is one paired bar: its full fingerprint, and whether it's linked
// to serve now.
type Device struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Linked      bool   `json:"linked"`
	// FW is its firmware's version, from its hello, while linked.
	FW string `json:"fw,omitempty"`
}

// DeviceRequest is POST /api/devices/revoke's body.
type DeviceRequest struct {
	Name string `json:"name"`
}

// FirmwareAnswer is GET /api/firmware's (D45; lane flash, firmware.go): the
// shipped version and the folder it's from, or why there's none.
type FirmwareAnswer struct {
	Version string `json:"version,omitempty"`
	From    string `json:"from,omitempty"`
	Problem string `json:"problem,omitempty"`
	// LLMBar is this llm-bar's own version, which Manage's This Mac shows
	// (R10.1): the firmware's it was built with (R13.4), with or without a
	// folder to flash.
	LLMBar string `json:"llm_bar"`
}

// LoginRequest is POST /api/login's body (D48; lane mac, login.go).
type LoginRequest struct {
	On      bool `json:"on"`
	Consent bool `json:"consent"`
}

// LoginAnswer is GET /api/login's and POST /api/login's: the agent, and the
// commands to run in Terminal. The page runs none of them (decision 8); on
// a Homebrew install, Start serve now is POST /api/login/brew's (D78).
type LoginAnswer struct {
	// Agent is the agent's path, and On whether it's there.
	Agent string `json:"agent"`
	On    bool   `json:"on"`
	// Binary is the binary an agent already there runs; Other is true when
	// it isn't this one.
	Binary string `json:"binary,omitempty"`
	Other  bool   `json:"other,omitempty"`
	// Plist is what it would write, without consent.
	Plist string `json:"plist,omitempty"`
	// Written is true when this call wrote or removed the agent.
	Written  bool     `json:"written,omitempty"`
	Commands []string `json:"commands,omitempty"`
}

// BrewAnswer is POST /api/login/brew's (phase 6's D78; lane page,
// login_brew.go): whether brew services start llm-bar exited 0, and, when
// it didn't, its last line of output, or why it didn't run to the end.
type BrewAnswer struct {
	OK   bool   `json:"ok"`
	Last string `json:"last,omitempty"`
}

// A StreamLine is one event of GET /api/streams (D49; lane page,
// streams.go): one line of text on one channel, steps, serve or bar. A line
// that held a secret goes out as "(a line held a secret and wasn't shown)".
type StreamLine struct {
	Channel string `json:"channel"`
	Line    string `json:"line"`
}
