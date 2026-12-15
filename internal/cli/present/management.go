package clipresent

import (
	"fmt"
	"io"
	"strings"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/workflow/authoring"
)

// HandoffJSON names the request even when an already satisfied release
// leaves no installed projection to report in the action list.
type HandoffJSON struct {
	Resources      []string `json:"resources"`
	Targets        []string `json:"targets,omitempty"`
	Scope          string   `json:"scope,omitempty"`
	Key            string   `json:"key,omitempty"`
	ChangeRequired bool     `json:"change_required"`
}

func HandoffSelection(selected desired.ManagementSelection) *HandoffJSON {
	request := &HandoffJSON{Targets: targetStrings(selected.Targets), Scope: string(selected.Scope), Key: selected.Key.String()}
	for _, id := range selected.Resources {
		request.Resources = append(request.Resources, ResourceReference(id.Kind(), id.Name()))
	}
	return request
}

type PolicyUnitJSON struct {
	ResourceID     string `json:"resource_id"`
	Scope          string `json:"scope"`
	Target         string `json:"target,omitempty"`
	Key            string `json:"key,omitempty"`
	SelectorMember bool   `json:"selector_member,omitempty"`
	Choice         string `json:"choice,omitempty"`
	Revision       string `json:"revision,omitempty"`
}

type PolicyPlacementJSON struct {
	ResourceID  string   `json:"resource_id"`
	Scope       string   `json:"scope"`
	Destination string   `json:"destination"`
	Consumers   []string `json:"consumers"`
	Managed     []string `json:"managed"`
}

func ManagementPolicy(result authoring.PolicyResult) ManifestAuthoringJSONOutput {
	operation := string(result.Operation)
	out := ManifestAuthoringJSONOutput{
		Command: operation, Operation: operation, Mode: string(result.Mode), ManifestPath: result.ManifestPath,
		Changes: []ManifestAuthoringJSONChange{}, Policy: "unchanged", Management: "unchanged", Host: "unchanged",
		Lockfile: &ManifestAuthoringJSONLockfile{Path: result.LockfilePath, Status: string(result.Lockfile)}, NeedsLock: &result.NeedsLock,
	}
	if len(result.Changed) > 0 {
		out.Policy = "written"
		if result.Mode == authoring.AuthoringModeDryRun {
			out.Policy = "proposed"
		}
	}
	members := make(map[entity.ID]bool)
	for _, id := range result.SelectorMembers {
		members[id] = true
	}
	choices := make(map[entity.ID]authoring.PolicyChoice)
	for _, choice := range result.Choices {
		choices[choice.Resource] = choice
	}

	var previous entity.ID
	for _, unit := range result.Selected {
		id := unit.Resource()
		if id != previous {
			out.ResourceCount++
			previous = id
		}
		row := PolicyUnitJSON{
			ResourceID: ResourceReference(id.Kind(), id.Name()), Scope: string(unit.Scope()),
			Target: string(unit.Target()), Key: unit.Key().String(), SelectorMember: members[id],
		}
		if choice, ok := choices[id]; ok {
			row.Choice = "selected"
			if choice.Retained {
				row.Choice = "retained"
			}
			row.Revision = string(choice.Revision)
		}
		out.Selected = append(out.Selected, row)
	}
	for _, unit := range result.Changed {
		id := unit.Resource()
		out.Changes = append(out.Changes, ManifestAuthoringJSONChange{
			Operation: operation, ResourceID: ResourceReference(id.Kind(), id.Name()),
			Resource: authoringJSONResource(string(id.Kind()), id.Name()),
			Target:   string(unit.Target()), Scope: string(unit.Scope()), Key: unit.Key().String(),
		})
	}
	for _, place := range result.Placements {
		out.Placements = append(out.Placements, PolicyPlacementJSON{
			ResourceID: ResourceReference(place.Resource.Kind(), place.Resource.Name()),
			Scope:      string(place.Scope), Destination: place.Destination,
			Consumers: targetStrings(place.Consumers), Managed: targetStrings(place.Managed),
		})
	}

	if result.Operation == authoring.Unmanage {
		out.NextStep = "Use release to give up local management. To drop one user of a still-managed installation, preview daem apply --dry-run instead."
	} else {
		out.NextStep = "Use adopt for a matching unowned installation, or apply to reconcile the workspace."
	}
	if result.NeedsLock {
		out.NextStep += " Run daem lock before reconciliation."
	}
	if out.Policy == "proposed" {
		out.NextStep = "Repeat without --dry-run to write the policy. " + out.NextStep
	}
	return out
}

func PrintManagementPolicy(output io.Writer, out ManifestAuthoringJSONOutput) {
	fmt.Fprintf(output, "%s: policy %s\nmanifest: %s\n", out.Command, out.Policy, Escape(out.ManifestPath))
	for _, row := range out.Selected {
		fmt.Fprintf(output, "  %s (%s", Escape(row.ResourceID), row.Scope)
		if row.Target != "" {
			fmt.Fprintf(output, ", %s", row.Target)
		}
		if row.Key != "" {
			fmt.Fprintf(output, ", key %s", Quote(row.Key))
		}
		if row.SelectorMember {
			fmt.Fprint(output, ", group member")
		}
		if row.Choice != "" {
			fmt.Fprintf(output, ", source %s", row.Choice)
		}
		if row.Revision != "" {
			fmt.Fprintf(output, " %s", Escape(row.Revision))
		}
		fmt.Fprintln(output, ")")
	}
	for _, place := range out.Placements {
		fmt.Fprintf(output, "  %s: %s (%s)\n", Escape(place.ResourceID), Escape(place.Destination), strings.Join(place.Consumers, ", "))
		if len(place.Consumers) > 1 && len(place.Managed) > 0 && len(place.Managed) < len(place.Consumers) {
			fmt.Fprintf(output, "  daem can still create, explicitly adopt or update this shared path for %s. Other targets may see those changes.\n", strings.Join(place.Managed, ", "))
		}
	}
	printAuthoringLockfileLine(output, AuthoringLockfile{Path: out.Lockfile.Path, Status: out.Lockfile.Status})
	fmt.Fprintln(output, "Local management and installed content are unchanged.")
	fmt.Fprintln(output, "Next:", out.NextStep)
}
