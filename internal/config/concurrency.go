package config

func init() {
	registerTopKey(key{
		name: "concurrency",
		typ:  integer{min: 1},
		def:  4, // record 0004: a run fetches four repos at a time by default
		doc:  "How many repos a run fetches at the same time. At least 1.",
	}, func(c *Config, v any) { c.Concurrency = v.(int) })
}
