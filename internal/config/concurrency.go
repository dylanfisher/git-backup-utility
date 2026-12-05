package config

func init() {
	const name = "concurrency"
	registerTopKey(key{
		name: name,
		// The run sizes its pool of git processes from this. 64 is well past the point where
		// the network, not the number of fetches, limits a run, and it keeps a typo such as
		// 4000 from starting thousands of git processes and connections to one host.
		typ: integer{min: 1, max: 64},
		def: 4, // record 0004: a run fetches four repos at a time by default
		doc: "How many repos a run fetches at the same time, from 1 to 64.",
	}, func(c *Config, v values) { c.Concurrency = v.integer(name) })
}
