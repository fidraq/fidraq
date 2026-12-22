package payments

import (
	"encoding/json"
)

type testEvents struct{}

func (testEvents) Render(e Event) ([]byte, error) {
	return json.Marshal(map[string]any{"type": e.Type, "intent": e.Intent != nil, "session": e.Session != nil})
}
