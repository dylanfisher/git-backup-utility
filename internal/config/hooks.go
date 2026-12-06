package config

// Hooks are the commands a run starts when it finishes, from the "on_failure" and
// "on_success" keys (record 0019). Each is a line for /bin/sh -c, kept as written, or "" for
// none.
type Hooks struct {
	OnFailure string
	OnSuccess string
}

func init() {
	const onFailure, onSuccess = "on_failure", "on_success"
	registerTopKey(key{
		name:    onFailure,
		typ:     text{},
		example: `curl -fsS -m 10 --retry 3 -d "$GBU_SUMMARY" https://ntfy.sh/your-topic`,
		doc: `A command line, run by /bin/sh after a "gbu run" that failed, was canceled or stopped early, with ` +
			`the outcome in GBU_* environment variables. A hook never changes the run's exit code.`,
	}, func(c *Config, v values) { c.Hooks.OnFailure = v.str(onFailure) })
	registerTopKey(key{
		name:    onSuccess,
		typ:     text{},
		example: "curl -fsS -m 10 --retry 3 https://hc-ping.com/your-check-uuid",
		doc: `A command line, run by /bin/sh after a "gbu run" that backed up everything, with ` +
			`the GBU_* variables on_failure gets. Neither hook runs for --dry-run.`,
	}, func(c *Config, v values) { c.Hooks.OnSuccess = v.str(onSuccess) })
}
