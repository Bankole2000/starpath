package deploy

import (
	"encoding/json"
	"testing"
)

// toDoc turns a value into the decoded-JSON form contracts.Validate takes.
func toDoc(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}
