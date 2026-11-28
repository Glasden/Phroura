package helper

import "encoding/json"

// Round-trip the persisted shape so new fields go through the same redaction.
// Keep the live value for Git paths and for verifying the reviewer cwd.
func redactReviewRecord[T any](c *cli, record T) (T, error) {
	var safe T
	data, err := json.Marshal(record)
	if err != nil {
		return safe, err
	}
	err = json.Unmarshal([]byte(c.redactDelegateBrief(string(data))), &safe)
	return safe, err
}
