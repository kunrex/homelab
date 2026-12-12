package transports

import "testing"

func TestInteractionMessageStrictFields(t *testing.T) {
	for _, data := range []string{
		`{"id":"a","type":"request","prompt":"?","actions":[{"id":"r","kind":"reply_text"}],"session_id":"forged"}`,
		`{"id":"a","type":"request","prompt":"?","actions":[{"id":"r","kind":"reply_text","extra":1}]}`,
		`{"id":"a","type":"request","prompt":"?","actions":[{"id":"r","kind":"reply_text"}],"state":null}`,
		`{"id":"a","type":"request","prompt":" ","actions":[{"id":"r","kind":"reply_text"}]}`,
		`{"id":"a","type":"state_update","state":"working","prompt":null}`,
		`{"id":"a","type":"state_update","state":"needs_input","actions":[]}`,
		`{"id":"a","type":"completed","actions":null}`,
		`{"id":"a","type":"completed","prompt":"?"}`,
		`{"id":"a","type":"response_ack","response_id":"uuid","actions":null}`,
		`{"id":"a","type":"response_ack"}`,
		`{"id":"a","type":"request","prompt":"?","actions":[]}`,
	} {
		if _, valid := decodeAgentSocketMessage([]byte(data)); valid {
			t.Errorf("accepted %s", data)
		}
	}
	for _, data := range []string{
		`{"id":" a ","type":"request","prompt":"?","actions":[{"id":"r","kind":"reply_text"}]}`,
		`{"id":"a","type":"response_ack","response_id":"uuid"}`,
		`{"id":"a","type":"completed"}`,
		`{"id":"a","type":"state_update","state":"needs_input"}`,
	} {
		if _, valid := decodeAgentSocketMessage([]byte(data)); !valid {
			t.Errorf("rejected %s", data)
		}
	}
}
