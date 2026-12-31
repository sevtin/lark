package messagesync

import (
	"testing"
	"time"
)

func TestCheckpointScopeSignatureAndExpiry(t *testing.T) {
	signer, err := NewTokens("secret")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0)
	signer.now = func() time.Time { return now }
	token, err := signer.Encode(Checkpoint{Kind: "changes", UID: 42, ConvID: 9, Epoch: "e", After: 10, Sequence: 9007199254740993, Through: 20})
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := signer.Decode(token, "changes", 42, 9)
	if err != nil || checkpoint.Sequence != 9007199254740993 {
		t.Fatalf("lost exact position: %+v %v", checkpoint, err)
	}
	for _, tc := range []struct {
		value, kind string
		uid         int64
		conv        uint64
	}{{token, "baseline", 42, 9}, {token, "changes", 43, 9}, {token, "changes", 42, 10}, {token + "x", "changes", 42, 9}} {
		if _, err := signer.Decode(tc.value, tc.kind, tc.uid, tc.conv); err != ErrInvalidToken {
			t.Fatalf("accepted foreign or modified checkpoint: %v", err)
		}
	}
	now = now.Add(tokenLifetime)
	if _, err := signer.Decode(token, "changes", 42, 9); err != ErrInvalidToken {
		t.Fatalf("accepted expired checkpoint: %v", err)
	}
}
