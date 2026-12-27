package transcript

import (
	"reflect"
	"testing"
)

func TestMap(t *testing.T) {
	const f = "testdata/map.jsonl"
	got, err := Map(f, "run prompt")
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "claude-opus-5-5" {
		t.Fatalf("model %q", got.Model)
	}
	// the Read before the run prompt does not count; message m1 is one model call written twice
	want := []Station{{"You", 2, 0}, {"Model", 2, 0}, {"Files", 1, 0}, {"Shell", 1, 0}, {"Network", 2, 1},
		{"Agents", 1, 0}, {"Skills", 1, 0}, {"Hooks", 3, 2}, {"Memory", 1, 0}}
	if !reflect.DeepEqual(got.Stations, want) {
		t.Fatalf("stations\n got %+v\nwant %+v", got.Stations, want)
	}
	if len(got.Steps) != 7 {
		t.Fatalf("steps %+v", got.Steps)
	}
	if s := got.Steps[0]; s != (Step{"Network", "Bash: git push origin x && echo ok", "2026-01-01T00:00:01Z", 2000, true}) {
		t.Fatalf("step 0 %+v", s)
	}
	if s := got.Steps[1]; s.Station != "Memory" || s.Ms != 1000 || s.Failed {
		t.Fatalf("step 1 %+v", s)
	}
	if s := got.Steps[4]; s.Station != "Network" || s.Ms != 0 { // no result yet
		t.Fatalf("step 4 %+v", s)
	}
	if all, _ := Map(f, ""); all.Stations[2].Count != 2 || all.Model != "claude-opus-5-5" {
		t.Fatalf("whole file %+v", all)
	}
	if _, err := Map("testdata/missing", ""); err == nil {
		t.Fatal("want error")
	}
}

func TestBashStation(t *testing.T) {
	for cmd, want := range map[string]string{
		"git push":                       "Network",
		"git -C /x fetch origin":         "Network",
		"git status":                     "Shell",
		"cd /x && sudo curl -s http://a": "Network",
		"cat a | grep b | wc -l":         "Files",
		"echo hi":                        "Shell",
		"FOO=1 rtk grep x y":             "Files",
		"npm ci && npm run build":        "Network",
		"go test ./...":                  "Shell",
		`grep -n "a\|b" x.go | head`:     "Files",
		`echo "a; curl x"`:               "Shell",
		"argocd app get x":               "Network",
	} {
		if got := bashStation(cmd); got != want {
			t.Errorf("%q: got %s want %s", cmd, got, want)
		}
	}
}
