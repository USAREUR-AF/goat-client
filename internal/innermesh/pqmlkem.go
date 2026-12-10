package innermesh

import "os"

// NetBird reads its ML-KEM client settings from these variables; the embed
// API has no option for them. They are the documented counterparts of
// `netbird up --enable-pq-mlkem` and `--pq-mlkem-strict`.
const (
	envPqMlkemEnabled = "NB_ENABLE_PQ_MLKEM"
	envPqMlkemStrict  = "NB_PQ_MLKEM_STRICT"
)

// applyPqMlkem sets the ML-KEM variables for the embedded client when the
// bundle turns ML-KEM on. Strict implies enabled. When the bundle leaves it
// off, nothing is set: the management account floor still applies, and a
// value the daemon was started with stays in force.
func applyPqMlkem(cfg Config) error {
	if !cfg.PqMlkemEnabled && !cfg.PqMlkemStrict {
		return nil
	}
	if err := os.Setenv(envPqMlkemEnabled, "true"); err != nil {
		return err
	}
	if cfg.PqMlkemStrict {
		return os.Setenv(envPqMlkemStrict, "true")
	}
	return nil
}
