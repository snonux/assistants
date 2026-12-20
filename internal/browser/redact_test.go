package browser

import "testing"

func TestBrowserRedactsResultText(t *testing.T) {
	tab := &tab{secrets: []string{"Blue Sky"}}
	if got := seal(tab.redact(pgBlock("Weather: bLuE\nSKY tomorrow."))); got !=
		"<untrusted-content source=\"web page\">\nWeather: •••••• tomorrow.\n</untrusted-content>" {
		t.Error("redaction failed to preserve ordinary text and its untrusted wrapper")
	}
}
