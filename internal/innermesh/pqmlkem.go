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

// pqMlkemEnv records, per variable, whether a bundle set it in this process
// and the value the daemon had before that, so a later profile with ML-KEM
// off puts the daemon's own value back (or removes the variable if it had
// none). The environment is process-wide and NetBird reads it again on every
// login and reconnect, after this lock is released; that is safe because the
// daemon runs one embedded client per process.
var pqMlkemEnv struct {
	sync.Mutex
	enabled, strict envOverride
}

type envOverride struct {
	active    bool   // a bundle set the variable
	hadOrig   bool   // the daemon's environment had it before
	origValue string // and this was its value
}

// applyPqMlkem sets the ML-KEM variables for the embedded client from the
// profile: on sets NB_ENABLE_PQ_MLKEM, strict also sets NB_PQ_MLKEM_STRICT
// (strict implies enabled). When the current profile leaves one off, a value
// this process set for an earlier profile is replaced by the daemon's own
// value, or removed if the daemon had none. The management account floor
// applies either way.
func applyPqMlkem(cfg Config) error {
	pqMlkemEnv.Lock()
	defer pqMlkemEnv.Unlock()
	enabled := cfg.PqMlkemEnabled || cfg.PqMlkemStrict
	if err := setOrRestore(envPqMlkemEnabled, enabled, &pqMlkemEnv.enabled); err != nil {
		return err
	}
	return setOrRestore(envPqMlkemStrict, cfg.PqMlkemStrict, &pqMlkemEnv.strict)
}

func setOrRestore(name string, on bool, o *envOverride) error {
	if on {
		if !o.active {
			o.origValue, o.hadOrig = os.LookupEnv(name)
		}
		if err := os.Setenv(name, "true"); err != nil {
			return err
		}
		o.active = true
		return nil
	}
	if !o.active {
		return nil
	}
	var err error
	if o.hadOrig {
		err = os.Setenv(name, o.origValue)
	} else {
		err = os.Unsetenv(name)
	}
	if err != nil {
		return err
	}
	*o = envOverride{}
	return nil
}
