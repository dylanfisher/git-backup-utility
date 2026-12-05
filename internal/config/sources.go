package config

// sources holds the source kinds. Each kind registers itself in its own source_<kind>.go.
var sources = newKindedList[SourceSettings]("source")

func init() {
	const name = "sources"
	registerTopKey(key{
		name:     name,
		typ:      sources,
		required: true,
		doc:      "Where the repos to back up come from. Each run backs up every repo of every source.",
	}, func(c *Config, v values) {
		for _, e := range v[name].([]named[SourceSettings]) {
			c.Sources = append(c.Sources, Source{Name: e.name, Settings: e.settings})
		}
	})
}
