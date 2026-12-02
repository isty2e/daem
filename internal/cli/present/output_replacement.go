package clipresent

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/isty2e/daem/internal/desired/entity"

	"github.com/isty2e/daem/internal/target"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
)

func outputReplacementJSON(d applyworkflow.NativeReplacementDisclosure, mode string, count int) ([]byte, error) {
	type member struct {
		Path   string `json:"path"`
		Action string `json:"action"`
	}
	type placement struct {
		Members           []member                     `json:"members,omitempty"`
		InstalledBaseline string                       `json:"installed_baseline"`
		File              string                       `json:"file"`
		Referent          string                       `json:"referent,omitempty"`
		Targets           []target.Target              `json:"targets"`
		Hooks             []applyworkflow.HookConsumer `json:"referenced_by,omitempty"`
		Action            string                       `json:"action"`
	}
	outputs := make([]placement, 0, len(d.Outputs))
	for _, o := range d.Outputs {
		for _, value := range []string{o.File, o.Referent} {
			if value != "" {
				if err := checkExactDisclosureIdentifier("output file", value); err != nil {
					return nil, err
				}
			}
		}
		for _, hook := range o.Hooks {
			if err := checkExactDisclosureIdentifier("hook name", hook.Name); err != nil {
				return nil, err
			}
		}
		var members []member
		for _, m := range o.Members {
			if err := checkExactDisclosureIdentifier("member path", m.Path); err != nil {
				return nil, err
			}
			members = append(members, member{m.Path, m.Action})
		}
		outputs = append(outputs, placement{members, string(o.InstalledBaseline), o.File, o.Referent, o.Consumers, o.Hooks, o.Action})
	}
	kind := ResourceKindName(d.Declaration.Kind())
	if d.Declaration.Kind() == entity.KindHookAsset {
		kind = "hook-asset"
	}
	return json.MarshalIndent(struct {
		Version     int         `json:"schema_version"`
		Command     string      `json:"command"`
		Mode        string      `json:"mode"`
		Fingerprint string      `json:"fingerprint"`
		Name        string      `json:"declaration"`
		Count       int         `json:"action_count"`
		Outputs     []placement `json:"outputs"`
	}{1, "replace " + kind, mode, d.Fingerprint, d.Declaration.Name(), count, outputs}, "", "  ")
}

func printReplacementFiles(out io.Writer, d applyworkflow.NativeReplacementDisclosure) error {
	for _, o := range d.Outputs {
		if _, err := fmt.Fprintf(out, "  %s: %s (targets: %v)\n", o.Action, Escape(o.File), o.Consumers); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "    installed baseline: %s\n", o.InstalledBaseline.Description()); err != nil {
			return err
		}
		for _, hook := range o.Hooks {
			if _, err := fmt.Fprintf(out, "    referenced by: hook/%s (%s)\n", Escape(hook.Name), hook.Target); err != nil {
				return err
			}
		}
		for _, m := range o.Members {
			if _, err := fmt.Fprintf(out, "    %s: %s\n", m.Action, humanErrorDetail(m.Path)); err != nil {
				return err
			}
		}
		if o.Referent != "" && o.Referent != o.File {
			if _, err := fmt.Fprintf(out, "    qualified file: %s\n", Escape(o.Referent)); err != nil {
				return err
			}
		}
	}
	return nil
}
