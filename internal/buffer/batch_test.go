package buffer

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestJSONLimitAndReset(t *testing.T) {
	var batch Batch
	raw := bytes.Repeat([]byte(" "), MaxBytes-envelope)
	copy(raw, "{}")
	if !Fits(raw) || Fits(append(raw, ' ')) || !batch.CanAdd(raw) {
		t.Fatal("incorrect single-record limit")
	}
	batch.Add(raw)
	if batch.CanAdd([]byte("{}")) {
		t.Fatal("missing envelope or separator")
	}
	data, n := batch.Drain()
	if n != 1 || len(data) != MaxBytes || !json.Valid(data) || !batch.Empty() {
		t.Fatal("invalid batch")
	}
	for i := 0; i < MaxRecords; i++ {
		batch.Add([]byte("{}"))
	}
	if !batch.Full() || batch.CanAdd([]byte("{}")) {
		t.Fatal("count limit")
	}
}
