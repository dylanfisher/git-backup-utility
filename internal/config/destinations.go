package config

// destinations holds the destination kinds. Each kind registers itself in its own
// dest_<kind>.go.
var destinations = newKindedList[DestinationSettings]("destination")

func init() {
	const name = "destinations"
	registerTopKey(key{
		name:     name,
		typ:      destinations,
		required: true,
		doc:      "Where backups go. Each run brings every destination up to date with every repo.",
	}, func(c *Config, v values) {
		for _, e := range v[name].([]named[DestinationSettings]) {
			c.Destinations = append(c.Destinations, Destination{Name: e.name, Settings: e.settings})
		}
	})
}
