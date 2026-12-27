package hellonewappsdk

import "testing"

func TestParseDeepLink(t *testing.T) {
	const assetUUID = "11111111-1111-1111-1111-111111111111"
	dl, err := ParseDeepLink("hellonewapp://install/ripgrep?os=linux&arch=aarch64&asset_id=" + assetUUID)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if dl.Scheme != "hellonewapp" || dl.Action != "install" || dl.Slug != "ripgrep" || dl.OS != "linux" || dl.Arch != "aarch64" || dl.AssetID != assetUUID {
		t.Fatalf("unexpected parsed link: %+v", dl)
	}

	appLink, err := ParseDeepLink("hellonewapp://app/zed")
	if err != nil || appLink.Scheme != "hellonewapp" || appLink.Action != "app" || appLink.Slug != "zed" {
		t.Fatalf("app link failed: dl=%+v err=%v", appLink, err)
	}

	b, err := ParseDeepLink("hellonewapp://bundle?url=https%3A%2F%2Fhellonewapp.com%2Fstack")
	if err != nil || b.Action != "bundle" || b.URL != "https://hellonewapp.com/stack" {
		t.Fatalf("bundle link failed: dl=%+v err=%v", b, err)
	}

	ba, err := ParseDeepLink("hellonewapp://bundle?apps=ripgrep,zed,ripgrep")
	if err != nil || ba.Action != "bundle" || len(ba.Apps) != 2 || ba.Apps[0] != "ripgrep" || ba.Apps[1] != "zed" {
		t.Fatalf("bundle apps link failed: dl=%+v err=%v", ba, err)
	}

	for _, bad := range []string{
		"javascript://alert(1)",
		"hellonewapp://install/INVALID",
		"hellonewapp://install/ripgrep?asset_id=123",
		"hellonewapp://install/ripgrep?os=linux%20evil",
		"hellonewapp://bundle?url=http://127.0.0.1/x.json",
		"hellonewapp://bundle?url=https://evil.example/x.json",
		"hellonewapp://bundle?url=https://user:pass@hellonewapp.com/x.json",
		"hellonewapp://bundle?apps=INVALID",
		"hellonewapp://unknown/zed",
	} {
		if _, err := ParseDeepLink(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}
