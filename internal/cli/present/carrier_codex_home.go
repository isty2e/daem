package clipresent

import (
	"fmt"
	"io"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
)

type carrierCodexHomeJSON struct {
	Recorded *string `json:"recorded"`
	Selected *string `json:"selected"`
}

func codexHomeDisclosure(recorded, selected pathauthority.Reference) *carrierCodexHomeJSON {
	location := func(ref pathauthority.Reference) *string {
		if ref.IsZero() {
			return nil
		}
		value := ref.Locator()
		return &value
	}
	return &carrierCodexHomeJSON{Recorded: location(recorded), Selected: location(selected)}
}

func printCodexCarrierHomes(output io.Writer, home *carrierCodexHomeJSON) {
	if home == nil {
		return
	}
	recorded, selected := "not recorded", "could not be verified"
	if home.Recorded != nil {
		recorded = *home.Recorded
	}
	if home.Selected != nil {
		selected = *home.Selected
	}
	fmt.Fprintf(output, "    Codex home: recorded=%q selected=%q\n", recorded, selected)
}
