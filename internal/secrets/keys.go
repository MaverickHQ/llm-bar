package secrets

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// A Key is one key an app uses (D40): its name, as `llm-bar key set <name>`
// takes it; what uses it; and where it's kept. Never its value.
type Key struct {
	// Name is "tfl" for TfL's key, or a provider's name, such as "claude".
	Name string
	// For says what uses it: TfL's sources, or the ops that call the
	// provider. "" if nothing does: the key is unused, not missing (D43).
	For string
	// Place is where it's kept in the secrets file; the zero Place for a
	// key from the environment.
	Place Place
	// Env is the environment variable it comes from, for an app's
	// key = "env:<VAR>"; "" otherwise.
	Env string
}

// Keys are the keys the app a uses: TfL's first, whose place is the tfl
// pack's own (D40), then, by name, each provider's whose config names one,
// as key = "secret:<name>", kept in the secrets file's [llm], or
// key = "env:<VAR>". A provider that names no key is left to the SDK's own,
// and isn't listed. a may be the zero App, for no app: then only TfL's.
func Keys(a config.App) []Key {
	keys := []Key{{Name: "tfl", For: tflFor(a), Place: TfL}}
	for _, name := range slices.Sorted(maps.Keys(a.Providers)) {
		if name == "tfl" {
			continue
		}
		k := Key{Name: name, For: opsOf(a, name)}
		switch kind, ref, _ := strings.Cut(a.Providers[name].KeyFrom, ":"); {
		case kind == "secret" && ref != "":
			k.Place = Place{Table: "llm", Name: ref}
		case kind == "env" && ref != "":
			k.Env = ref
		default:
			continue
		}
		keys = append(keys, k)
	}
	return keys
}

// ErrNoKey is Find's error for a name that isn't one of the app's keys.
var ErrNoKey = errors.New("no such key")

// Find is the key named name among the app a's. Its error lists the keys
// there are, and never quotes name, which could be a key typed in the
// wrong place.
func Find(a config.App, name string) (Key, error) {
	keys := Keys(a)
	var names []string
	for _, k := range keys {
		if k.Name == name {
			return k, nil
		}
		names = append(names, k.Name)
	}
	return Key{}, fmt.Errorf("%w: the app's keys are %s", ErrNoKey, strings.Join(names, ", "))
}

// IsSet is whether k has a value: at its place, by present, the places in
// the secrets file that hold one (Present), or, for a key from the
// environment, there.
func (k Key) IsSet(present map[Place]bool) bool {
	if k.Env != "" {
		return os.Getenv(k.Env) != ""
	}
	return present[k.Place]
}

// Where says where k is kept: its place in the secrets file at path, or
// its environment variable.
func (k Key) Where(path string) string {
	if k.Env != "" {
		return "the environment's " + k.Env
	}
	return k.Place.String() + " in " + path
}

// ErrFromEnv is the error for setting or removing a key from the
// environment, which llm-bar can't change (R6.5).
var ErrFromEnv = errors.New("this key comes from the environment, which llm-bar can't change")

// Set writes value as k in the secrets file at path, keeping the rest
// (Set). A key from the environment is refused.
func (k Key) Set(path, value string) error {
	if k.Env != "" {
		return fmt.Errorf("%w: set %s where it's set, or name a secret in the app's config", ErrFromEnv, k.Env)
	}
	return Set(path, k.Place, value)
}

// Remove removes k from the secrets file at path, keeping the rest, and
// says whether it was there. A key from the environment is refused.
func (k Key) Remove(path string) (bool, error) {
	if k.Env != "" {
		return false, fmt.Errorf("%w: unset %s where it's set", ErrFromEnv, k.Env)
	}
	return Remove(path, k.Place)
}

// tflFor is what uses TfL's key in a: its tfl sources, if it has any.
func tflFor(a config.App) string {
	for _, s := range a.Sources {
		if strings.HasPrefix(s.Pack, "tfl.") {
			return "TfL's sources"
		}
	}
	return ""
}

// opsOf is the ops of a that call the provider name, joined: "ask, brief,
// triage".
func opsOf(a config.App, name string) string {
	var ops []string
	for _, op := range a.Ops {
		if op.Provider == name {
			ops = append(ops, op.Name)
		}
	}
	return strings.Join(ops, ", ")
}
