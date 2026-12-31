package msgforward

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"github.com/bytedance/sonic"
	"math/rand"
	"testing"
)

func compressTargets(t *testing.T, value any) string {
	t.Helper()
	data, err := sonic.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return compressBytes(t, data)
}
func compressBytes(t *testing.T, data []byte) string {
	t.Helper()
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}
func TestTargetsHundredThousandRandomIDs(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	ids := make([]string, MaxTargets)
	for i := range ids {
		ids[i] = fmt.Sprint(uint64(i)<<40 | uint64(rng.Int63n(1<<40)))
	}
	encoded := compressTargets(t, []TargetGroup{{ConvType: 2, ConvIDs: ids}})
	got, err := DecodeTargets(encoded)
	if err != nil || len(got) != MaxTargets {
		t.Fatalf("100000 target decode: %d %v", len(got), err)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].ConvID >= got[i].ConvID {
			t.Fatal("targets not unique and ordered")
		}
	}
}
func TestTargetsDeduplicateAndRejectConflictingType(t *testing.T) {
	got, err := DecodeTargets(compressTargets(t, []TargetGroup{{ConvType: 1, ConvIDs: []string{"20", "3", "20"}}}))
	if err != nil || len(got) != 2 || got[0].ConvID != 3 || got[1].ConvID != 20 {
		t.Fatalf("targets: %v %v", got, err)
	}
	for _, groups := range [][]TargetGroup{
		{{ConvType: 1, ConvIDs: []string{"3"}}, {ConvType: 2, ConvIDs: []string{"3"}}},
		{{ConvType: 0, ConvIDs: []string{"3"}}}, {{ConvType: 1, ConvIDs: []string{"03"}}},
		{{ConvType: 1, ConvIDs: []string{"0"}}}, {{ConvType: 1, ConvIDs: []string{"18446744073709551616"}}}, nil,
	} {
		if _, err := DecodeTargets(compressTargets(t, groups)); err == nil {
			t.Fatalf("accepted invalid targets: %v", groups)
		}
	}
}
func TestTargetInputLimitsAndCorruption(t *testing.T) {
	tooMany := make([]string, MaxTargets+1)
	for i := range tooMany {
		tooMany[i] = "1"
	}
	values := []string{"not-base64", base64.StdEncoding.EncodeToString([]byte("not-gzip")), compressBytes(t, bytes.Repeat([]byte("x"), MaxDecodedBytes+1)), compressTargets(t, []TargetGroup{{ConvType: 1, ConvIDs: tooMany}})}
	valid := compressTargets(t, []TargetGroup{{ConvType: 1, ConvIDs: []string{"1"}}})
	raw, _ := base64.StdEncoding.DecodeString(valid)
	raw[len(raw)-1] ^= 1
	values = append(values, base64.StdEncoding.EncodeToString(raw))
	for _, value := range values {
		if _, err := DecodeTargets(value); err == nil {
			t.Fatal("accepted oversized or corrupted gzip payload")
		}
	}
}
func TestChildRequestStableAndTargetSpecific(t *testing.T) {
	task := "550e8400-e29b-41d4-a716-446655440000"
	a := ChildUUID(task, 3)
	if a != "1476c127-cc99-5121-a24a-bc43abc68d2c" {
		t.Fatal("UUIDv5 differs from standard URL namespace vector")
	}
	if !ValidTaskID(a) || a != ChildUUID(task, 3) || a == ChildUUID(task, 4) || a == ChildUUID("650e8400-e29b-41d4-a716-446655440000", 3) {
		t.Fatal("invalid child request identity")
	}
}
