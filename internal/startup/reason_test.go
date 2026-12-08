package startup

import "testing"

func TestReasonCatalogIsComplete(t *testing.T) {
	for code := range reasonCatalog {
		info := Describe(code)
		if info.Remedy == "" {
			t.Fatalf("reason %s has no remedy", code)
		}
		if info.Code != code {
			t.Fatalf("reason %s is mis-keyed in the catalog", code)
		}
	}
	// An unknown code fails closed on execution but not on the control center.
	unknown := Describe(ReasonCode("STARTUP_INVENTED"))
	if !unknown.BlocksExecution {
		t.Fatal("an unrecognised startup condition permitted execution")
	}
	if unknown.BlocksControlCenter {
		t.Fatal("an unrecognised startup condition hid the control center that would explain it")
	}
}

func TestReasonCatalogOnlyUsesCoreFatalConditionsToBlockControlCenter(t *testing.T) {
	// Every other reason code must be non-fatal to the control center.
	for code := range reasonCatalog {
		info := Describe(code)
		if info.BlocksControlCenter && !CoreFatal(code) {
			t.Fatalf("reason %s blocks the control center but is not a core-fatal condition", code)
		}
	}
}
