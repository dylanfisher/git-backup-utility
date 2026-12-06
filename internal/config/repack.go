package config

import "time"

func init() {
	const name = "repack_days"
	registerTopKey(key{
		name: name,
		// A repack rewrites mostly the packs added since the last one (record 0004), so a short
		// interval costs little. Past a year, a daily schedule would pile up hundreds of packs
		// between repacks, which slows every git that reads the repo.
		typ: integer{min: 1, max: 365},
		def: 7,
		doc: "How many days pass between repacks of each repo's cache and of its copies at local " +
			"destinations, from 1 to 365. A repack combines the small packs that each run adds.",
	}, func(c *Config, v values) { c.RepackInterval = time.Duration(v.integer(name)) * 24 * time.Hour })
}
