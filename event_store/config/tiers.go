package config

type StorageTier struct {
	Kind     string `yaml:"kind"`
	Locator  string `yaml:"locator"`
	Bucket   string `yaml:"bucket"`
	Prefix   string `yaml:"prefix"`
	Level    int    `yaml:"level"`
	Endpoint string `yaml:"endpoint"`
}
