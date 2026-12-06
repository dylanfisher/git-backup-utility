package config

import "time"

func init() {
	const name = "archive_days"
	registerTopKey(key{
		name: name,
		// No default: absent keeps every archive ref forever (record 0004). Zero is refused
		// rather than read as forever, so a value always means a retention. The floor of a
		// week stops a value meant in months or years, such as 1, from removing the history
		// of a force-push before anyone looks.
		typ:     integer{min: 7, max: 36500},
		example: 365,
		doc: "How many days archive refs, the history kept when a branch or tag is deleted or " +
			"rewritten upstream, are kept in the cache and at every destination, from 7 to 36500. " +
			"Leave it out to keep them forever. Removing a ref frees no space.",
	}, func(c *Config, v values) { c.ArchiveRetention = time.Duration(v.integer(name)) * 24 * time.Hour })
}
