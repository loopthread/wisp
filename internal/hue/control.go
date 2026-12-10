package hue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Patch is a partial CLIP v2 state update. Nil fields are omitted.
type Patch struct {
	On        *OnOff          `json:"on,omitempty"`
	Dimming   *Dimming        `json:"dimming,omitempty"`
	ColorTemp *ColorTempPatch `json:"color_temperature,omitempty"`
	Color     *Color          `json:"color,omitempty"`
}

// ColorTempPatch is the writable subset of ColorTemperature.
type ColorTempPatch struct {
	Mirek int `json:"mirek"`
}

func OnPatch(on bool) Patch           { return Patch{On: &OnOff{On: on}} }
func BrightnessPatch(b float64) Patch { return Patch{Dimming: &Dimming{Brightness: b}} }
func MirekPatch(mirek int) Patch      { return Patch{ColorTemp: &ColorTempPatch{Mirek: mirek}} }
func ColorPatch(x, y float64, gamut string) Patch {
	return Patch{Color: &Color{XY: XY{X: x, Y: y}, GamutType: gamut}}
}

// GroupedLight is the room-level control target with its live state.
type GroupedLight struct {
	ID               string            `json:"id"`
	Type             string            `json:"type"`
	On               OnOff             `json:"on"`
	Dimming          *Dimming          `json:"dimming,omitempty"`
	ColorTemperature *ColorTemperature `json:"color_temperature,omitempty"`
	Color            *Color            `json:"color,omitempty"`
}

// ListGroupedLights returns all grouped_light resources (room states).
func (c *Client) ListGroupedLights(ctx context.Context) ([]GroupedLight, error) {
	return getList[GroupedLight](ctx, c, "/clip/v2/resource/grouped_light")
}

func (c *Client) put(ctx context.Context, path string, patch Patch) error {
	payload, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	url := "https://" + c.host + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("hue-application-key", c.key)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var list apiList[json.RawMessage]
	if err := json.Unmarshal(body, &list); err == nil && len(list.Errors) > 0 {
		msgs := make([]string, len(list.Errors))
		for i, e := range list.Errors {
			msgs[i] = e.Description
		}
		return fmt.Errorf("%s: %s", path, strings.Join(msgs, "; "))
	}
	return nil
}

// SetGroupedLight applies a patch to a room (its grouped_light).
func (c *Client) SetGroupedLight(ctx context.Context, id string, patch Patch) error {
	return c.put(ctx, "/clip/v2/resource/grouped_light/"+id, patch)
}

// SetLight applies a patch to an individual light.
func (c *Client) SetLight(ctx context.Context, id string, patch Patch) error {
	return c.put(ctx, "/clip/v2/resource/light/"+id, patch)
}
