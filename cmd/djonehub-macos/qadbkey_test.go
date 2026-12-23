package main

import "testing"

func TestQADBKeyMatchesOpenSSLMD5Crypt(t *testing.T) {
	hash := md5Crypt("SH_adb_quectel", "14642900")
	want := "$1$14642900$FnHO1/cvaseL6pIr5k6Fl1"
	if hash != want {
		t.Fatalf("md5Crypt = %q, want %q", hash, want)
	}
	if key := generateQADBKey("14642900"); key != "FnHO1/cvaseL6pIr" {
		t.Fatalf("generateQADBKey = %q", key)
	}
}

func TestParseQADBKeyChallenge(t *testing.T) {
	response := "AT+QADBKEY?\r\n+QADBKEY: 14642900\r\nOK"
	if got := parseQADBKeyChallenge(response); got != "14642900" {
		t.Fatalf("challenge = %q", got)
	}
	if got := parseQADBKeyChallenge("ERROR"); got != "" {
		t.Fatalf("error response challenge = %q", got)
	}
}

func TestLegacyUACTupleRequiresADBSetup(t *testing.T) {
	legacy, err := parseUSBComposition(`+QCFG: "usbcfg",0x2C7C,0x125,1,1,1,1,1,0,1`)
	if err != nil {
		t.Fatalf("parse legacy UAC: %v", err)
	}
	if !legacy.isLegacyUACTarget() || legacy.isUACTarget() || legacy.hasADB() {
		t.Fatalf("legacy tuple classification = %#v", legacy)
	}
	full, err := parseUSBComposition(`+QCFG: "usbcfg",0x2C7C,0x125,1,1,1,1,1,1,1`)
	if err != nil {
		t.Fatalf("parse full UAC: %v", err)
	}
	if !full.isUACTarget() || !full.hasADB() || !full.hasUAC() {
		t.Fatalf("full tuple classification = %#v", full)
	}
}
