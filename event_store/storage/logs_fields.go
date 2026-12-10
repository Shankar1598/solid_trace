package storage

type AttributeCount struct {
	Name string        `json:"name"`
	Type AttributeType `json:"type"`
	Logs int64         `json:"logs"`
}
