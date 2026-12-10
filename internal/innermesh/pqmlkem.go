package innermesh

import (
	"os"
	"sync"
)

// NetBird reads its ML-KEM client settings from these variables; the embed
// API has no option for them. They are the documented counterparts of
// `netbird up --enable-pq-mlkem` and `--pq-mlkem-strict`.
const (
	envPqMlkemEnabled = "NB_ENABLE_PQ_MLKEM"
	envPqMlkemStrict  = "NB_PQ_MLKEM_STRICT"
)

// pqMlkemEnv records which variables a bundle set in this process, so that a
// later profile with ML-KEM off clears them again without touching a value
// the daemon was started with.
var pqMlkemEnv struct {
	sync.Mutex
	setEnabled, setStrict bool
}

// applyPqMlkem sets the ML-KEM variables for the embedded client from the
// profile: on sets NB_ENABLE_PQ_MLKEM, strict also sets NB_PQ_MLKEM_STRICT
// (strict implies enabled). A variable this process set for an earlier
// profile is removed when the current profile leaves it off; a value the
// daemon was started with stays, and the management account floor applies
// either way.
func applyPqMlkem(cfg Config) error {
	pqMlkemEnv.Lock()
	defer pqMlkemEnv.Unlock()
	enabled := cfg.PqMlkemEnabled || cfg.PqMlkemStrict
	if err := setOrClear(envPqMlkemEnabled, enabled, &pqMlkemEnv.setEnabled); err != nil {
		return err
	}
	return setOrClear(envPqMlkemStrict, cfg.PqMlkemStrict, &pqMlkemEnv.setStrict)
}

func setOrClear(name string, on bool, setByUs *bool) error {
	if on {
		if err := os.Setenv(name, "true"); err != nil {
			return err
		}
		*setByUs = true
		return nil
	}
	if *setByUs {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
		*setByUs = false
	}
	return nil
}
