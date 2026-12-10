package hue

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSetLightSendsPatch(t *testing.T) {
	var gotPath string
	var gotBody []byte
	client, _ := fakeBridge(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		if r.Method != http.MethodPut {
			t.Errorf("method = %s, want PUT", r.Method)
		}
		_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
	})
	patch := BrightnessPatch(42)
	patch.On = &OnOff{On: true}
	if err := client.SetLight(context.Background(), "light-9", patch); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/clip/v2/resource/light/light-9" {
		t.Errorf("path = %s", gotPath)
	}
	var decoded map[string]any
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["on"].(map[string]any)["on"] != true {
		t.Errorf("body on missing: %s", gotBody)
	}
	if decoded["dimming"].(map[string]any)["brightness"] != 42.0 {
		t.Errorf("body dimming missing: %s", gotBody)
	}
}

func TestSetGroupedLightPath(t *testing.T) {
	var gotPath string
	client, _ := fakeBridge(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
	})
	if err := client.SetGroupedLight(context.Background(), "grp-1", MirekPatch(370)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(gotPath, "/clip/v2/resource/grouped_light/grp-1") {
		t.Errorf("path = %s", gotPath)
	}
}
