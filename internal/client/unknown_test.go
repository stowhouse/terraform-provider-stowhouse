package client

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"
)

func TestUnknownFields(t *testing.T) {
	type inner struct {
		A string `json:"a,omitzero"`
	}
	type spec struct {
		Name string    `json:"name"`
		In   *inner    `json:"in,omitzero"`
		List []inner   `json:"list"`
		Tags *DistTags `json:"tags"`
	}
	for js, want := range map[string][]string{
		`{"name":"x","in":{"a":""},"list":[{"a":"b"}],"tags":["t"]}`: nil,
		`{"new":false,"gone":null,"in":{"a":"","b":1}}`:              {"in.b", "new"},
		`{"list":[{"z":1},{"z":2}]}`:                                 {"list.z"},
		`null`:                                                       nil,
	} {
		if got := unknownFields(json.RawMessage(js), reflect.TypeFor[*spec]()); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", js, got, want)
		}
	}
}

func TestReadsReportUnknownFields(t *testing.T) {
	c, _ := server(t, http.StatusOK, `"1"`, `{"name":"x","config":{"name":"x","from_the_future":{"a":1}}}`)
	r, err := c.GetRepository(context.Background(), "x")
	if err != nil || !slices.Equal(r.UnknownFields, []string{"from_the_future"}) {
		t.Errorf("repository: %v %v", r, err)
	}
	f, err := c.GetFederationRule(context.Background(), "x")
	if err != nil || !slices.Equal(f.UnknownFields, []string{"from_the_future"}) {
		t.Errorf("federation rule: %v %v", f, err)
	}
}
