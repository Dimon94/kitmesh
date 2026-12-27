package personal

import "time"

type SkillUsage struct {
	Name   string        `json:"name"`
	Level  ExposureLevel `json:"level"`
	Tokens int           `json:"tokens"`
}

type LoadSnapshot struct {
	At          time.Time    `json:"at"`
	Host        Host         `json:"host"`
	IndexTokens int          `json:"indexTokens"`
	Skills      []SkillUsage `json:"skills"`
}

type StartupRecord struct {
	Host Host
	At   time.Time
}

func EstimateTokens(characters int) int {
	return (characters + 3) / 4
}
