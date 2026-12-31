package service

import "testing"

func TestPasswordMatchUsesStoredMD5Directly(t *testing.T) {
	digest := "e10adc3949ba59abbe56e057f20f883e"
	if !passwordMatch(digest, digest) {
		t.Fatal("matching MD5 rejected")
	}
	for _, value := range []string{"123456", "", "e10adc3949ba59abbe56e057f20f883f", "E10ADC3949BA59ABBE56E057F20F883E"} {
		if passwordMatch(digest, value) {
			t.Fatal("invalid or different digest accepted")
		}
	}
	if passwordMatch("$2a$10$legacy-bcrypt-value", digest) {
		t.Fatal("legacy bcrypt treated as MD5")
	}
}
