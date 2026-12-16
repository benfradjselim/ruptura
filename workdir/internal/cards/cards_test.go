package cards

import (
	"os"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/sources"
)

const catalogDir = "../../../failures"

// engineModes are the failure modes the engine reports: the detectors'
// modes, crash_loop set by the API from restarts and back-off events, and
// every mode of the engine's catalog cards.
var engineModes = withCardModes(set(string(failuremodes.ModeSaturation), string(failuremodes.ModeCPUThrottling), string(failuremodes.ModeStartupStuck),
	string(failuremodes.ModeReplicasUnavailable), string(failuremodes.ModeRecurrentFailure), string(failuremodes.ModeRolloutStuck),
	string(failuremodes.ModeReplicaDivergence), string(failuremodes.ModeReleaseRegression), string(failuremodes.ModeOOMKilled), "crash_loop"))

func withCardModes(modes map[string]bool) map[string]bool {
	for mode := range engineCardLevels() {
		modes[mode] = true
	}
	return modes
}

// engineCardLevels maps each failure mode of the engine's catalog cards to
// the levels of the cards that run it.
func engineCardLevels() map[string]map[string]bool {
	catalog, err := sources.LoadCatalog()
	if err != nil {
		panic("engine catalog: " + err.Error())
	}
	levels := map[string]map[string]bool{}
	add := func(mode, level string) {
		if levels[mode] == nil {
			levels[mode] = map[string]bool{}
		}
		levels[mode][level] = true
	}
	for _, c := range catalog.Cards {
		if c.FailureMode != "" {
			add(c.FailureMode, c.Level)
		}
		for _, mode := range c.Modes {
			add(mode, c.Level)
		}
	}
	return levels
}

func loadCatalog(t *testing.T) []Card {
	t.Helper()
	if _, err := os.Stat(catalogDir); os.IsNotExist(err) {
		t.Skipf("%s is outside this checkout, as in an image build context", catalogDir)
	}
	cards, err := Load(os.DirFS(catalogDir))
	if err != nil {
		t.Fatal(err)
	}
	return cards
}

func TestCatalogCards(t *testing.T) {
	cards := loadCatalog(t)
	if err := Validate(cards); err != nil {
		t.Error(err)
	}
	for _, c := range cards {
		if c.Ruptura.Mode != "" && !engineModes[c.Ruptura.Mode] {
			t.Errorf("card %s: mode %q is not a failure mode of the engine", c.ID, c.Ruptura.Mode)
		}
	}
}

func TestEveryEngineModeHasACard(t *testing.T) {
	covered := map[string]bool{}
	for _, c := range loadCatalog(t) {
		covered[c.Ruptura.Mode] = true
	}
	var missing []string
	for mode := range engineModes {
		if !covered[mode] {
			missing = append(missing, mode)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("engine modes without a catalog card: %v", missing)
	}
}

func TestLevelIsTheEngineLevel(t *testing.T) {
	engine := engineCardLevels()
	for _, c := range loadCatalog(t) {
		want, ok := engine[c.Ruptura.Mode]
		if ok && !want[c.Level] {
			t.Errorf("card %s: level %q, the engine runs mode %s on %v", c.ID, c.Level, c.Ruptura.Mode, keys(want))
		}
	}
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

const validCard = `
- id: node-filesystem-filling
  title: Node filesystem filling up
  level: node
  area: node
  symptom: Free space falls
  impact: DiskPressure
  detect: {inputs: [node_filesystem_avail_bytes], rule: Free space below a threshold}
  predict: {possible: "yes", precursor: Steady fall}
  predictability: predictable
  predictability_reason: Free space falls toward zero.
  propagates_to: [every pod of the node]
  action: Clean or grow the filesystem
  sources: [node-exporter NodeFilesystemSpaceFillingUp]
  ruptura: {status: implemented, mode: node_filesystem_filling}
  engine:
    - id: node-filesystem-filling
      kind: predicted
      usage: node_filesystem_size_bytes - node_filesystem_avail_bytes
      capacity: node_filesystem_size_bytes
      horizon: 6h
`

func TestLoadReadsEngineRules(t *testing.T) {
	fsys := fstest.MapFS{"node.yaml": {Data: []byte(validCard)}, "README.md": {Data: []byte("not a card")}}

	cards, err := Load(fsys)

	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || len(cards[0].Engine) != 1 || cards[0].Engine[0].Horizon.Hours() != 6 {
		t.Fatalf("got %+v", cards)
	}
	if err := Validate(cards); err != nil {
		t.Errorf("valid card rejected: %v", err)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name string
		fsys fstest.MapFS
		want string
	}{
		{"no file", fstest.MapFS{}, "no *.yaml file"},
		{"unknown field", fstest.MapFS{"a.yaml": {Data: []byte("- id: x\n  colour: red\n")}}, "a.yaml"},
		{"unknown engine field", fstest.MapFS{"a.yaml": {Data: []byte("- id: x\n  engine: [{id: x, query: up}]\n")}}, "a.yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.fsys)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want an error naming %q", err, tt.want)
			}
		})
	}
}

func TestValidateRejects(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Card)
		want   string
	}{
		{"bad id", func(c *Card) { c.ID = "Bad_ID" }, "unique kebab-case"},
		{"empty action", func(c *Card) { c.Action = "" }, "action is empty"},
		{"bad area", func(c *Card) { c.Area = "moon" }, "area"},
		{"bad level", func(c *Card) { c.Level = "galaxy" }, "level"},
		{"predictable without yes", func(c *Card) { c.Predict.Possible = "partial" }, "needs predict.possible yes"},
		{"planned with rules", func(c *Card) { c.Ruptura.Status = "planned"; c.Ruptura.Mode = "" }, "status planned"},
		{"bad rule kind", func(c *Card) { c.Engine = []EngineRule{{ID: "r", Kind: "guessed"}} }, "kind"},
		{"audit bad id", func(c *Card) { c.Audit = &Audit{ID: "X9", Kind: "finding", Condition: "c", Deadline: "none"} }, "id like N1"},
		{"audit deadline without history", func(c *Card) {
			c.Audit = &Audit{ID: "N1", Kind: "deadline", Condition: "c", Deadline: "trend_to_limit"}
		}, "minHistory"},
		{"audit finding with deadline", func(c *Card) { c.Audit = &Audit{ID: "C1", Kind: "finding", Condition: "c", Deadline: "trend_to_limit"} }, "deadline none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cards, err := Load(fstest.MapFS{"node.yaml": {Data: []byte(validCard)}})
			if err != nil {
				t.Fatal(err)
			}
			tt.change(&cards[0])

			err = Validate(cards)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want an error containing %q", err, tt.want)
			}
		})
	}
}

func TestValidateRejectsDuplicateIDs(t *testing.T) {
	cards, err := Load(fstest.MapFS{"a.yaml": {Data: []byte(validCard)}, "b.yaml": {Data: []byte(validCard)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(cards); err == nil || !strings.Contains(err.Error(), "unique") {
		t.Errorf("duplicate id accepted: %v", err)
	}
}

func TestAuditBlocks(t *testing.T) {
	cards := loadCatalog(t)
	ids := map[string]string{}
	for _, c := range cards {
		if c.Audit != nil {
			ids[c.Audit.ID] = c.ID
		}
	}
	for _, id := range []string{"W1", "W2", "W3", "N1", "N2", "NS1", "NS2", "C1", "C2"} {
		if ids[id] == "" {
			t.Errorf("no card carries audit risk %s", id)
		}
	}
	dup := []Card{cards[0], cards[1]}
	dup[0].Audit = &Audit{ID: "C9", Kind: "finding", Condition: "c", Deadline: "none"}
	dup[1].Audit = &Audit{ID: "C9", Kind: "finding", Condition: "c", Deadline: "none"}
	if err := Validate(dup); err == nil || !strings.Contains(err.Error(), "used twice") {
		t.Fatalf("duplicate audit id: %v", err)
	}
}
