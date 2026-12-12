package db

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

var ErrAccessSecretInvalid = errors.New("invalid access secret")

// normalizeAccessSecret accepts a JSON object (or null/empty) and returns its
// canonical encoding. Secrets are sealed before they reach PostgreSQL; this
// helper only enforces shape and size.
func normalizeAccessSecret(raw json.RawMessage, maxBytes int) ([]byte, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return []byte("{}"), nil
	}
	if len(raw) > maxBytes {
		return nil, fmt.Errorf("%w: exceeds %d bytes", ErrAccessSecretInvalid, maxBytes)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("%w: must be a JSON object", ErrAccessSecretInvalid)
	}
	if obj == nil {
		return []byte("{}"), nil
	}
	compact, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAccessSecretInvalid, err)
	}
	return compact, nil
}
