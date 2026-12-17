package clipresent

import (
	"cmp"
	"fmt"
	"io"
	"slices"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type managedChangeKey struct {
	resource entity.ID
	scope    target.Scope
	kind     reconcile.ManagedPathDecisionKind
	verb     string
	warning  string
}

type managedChangeLocation struct {
	resource entity.ID
	scope    target.Scope
	consumer target.Target
}

type managedChangeRow struct {
	key           managedChangeKey
	targets       []target.Target
	disambiguator string
	participation string
}

func printCompactManagedChanges(output io.Writer, decisions []reconcile.Decision, completed bool) {
	var selected []managedChangeRow
	occurrences := make(map[managedChangeLocation]int)
	for _, decision := range decisions {
		managed, ok := decision.ManagedPath()
		if !ok {
			continue
		}
		verb := compactManagedVerb(managed, completed)
		if verb == "" {
			continue
		}
		id, _ := topologyprojection.EntityID(managed.Subject())
		key := managedChangeKey{resource: id, scope: managed.Scope(), kind: managed.Kind(), verb: verb, warning: compactManagedNotice(managed)}
		consumers := managedPathRowTargets(managed)
		subject := identityDisclosureFor(displaySubjectID(managed.Subject())).Value()
		selected = append(selected, managedChangeRow{key: key, targets: consumers, disambiguator: subject, participation: managedParticipation(managed)})
		for _, consumer := range consumers {
			occurrences[managedChangeLocation{id, key.scope, consumer}]++
		}
	}

	var grouped []managedChangeRow
	mergeable := make(map[managedChangeKey]int)
	for _, row := range selected {
		overlap := false
		for _, consumer := range row.targets {
			if occurrences[managedChangeLocation{row.key.resource, row.key.scope, consumer}] > 1 {
				overlap = true
				break
			}
		}
		if overlap || len(row.targets) == 0 {
			grouped = append(grouped, row)
			continue
		}

		row.disambiguator = ""
		index, ok := mergeable[row.key]
		if !ok {
			mergeable[row.key] = len(grouped)
			grouped = append(grouped, row)
			continue
		}
		grouped[index].targets = append(grouped[index].targets, row.targets...)
		grouped[index].participation += row.participation
	}

	slices.SortStableFunc(grouped, func(left, right managedChangeRow) int {
		if order := entity.Compare(left.key.resource, right.key.resource); order != 0 {
			return order
		}
		leftRecord, rightRecord := left.key.kind == reconcile.ManagedPathRecord, right.key.kind == reconcile.ManagedPathRecord
		if leftRecord != rightRecord {
			if leftRecord {
				return 1
			}
			return -1
		}
		return cmp.Compare(left.key.kind, right.key.kind)
	})
	for _, row := range grouped {
		name := ResourceReference(row.key.resource.Kind(), row.key.resource.Name())
		location := changeLocation(row.targets, row.key.scope)
		if row.disambiguator != "" {
			location += "; subject=" + row.disambiguator
		}
		printChangeRow(output, row.key.verb, name, location)
		fmt.Fprint(output, row.participation)
		if row.key.warning != "" {
			fmt.Fprintln(output, "      "+row.key.warning)
		}
	}
}

func compactManagedVerb(decision reconcile.ManagedPathDecision, completed bool) string {
	if _, known := topologyprojection.EntityID(decision.Subject()); !known || decision.RetiresAbsentPrevious() || decision.HandsOffPrevious() {
		return ""
	}
	switch decision.Kind() {
	case reconcile.ManagedPathCreate:
		if completed {
			return "+ Added managed"
		}
		return "+ Add managed"
	case reconcile.ManagedPathReplace:
		if completed {
			return "~ Updated managed"
		}
		return "~ Update managed"
	case reconcile.ManagedPathRemove:
		if completed {
			return "- Removed managed"
		}
		return "- Remove managed"
	case reconcile.ManagedPathRecord:
		if decision.Reason() != reconcile.ReasonStateStale {
			return ""
		}
		if completed {
			return "~ Updated daem record"
		}
		return "~ Update daem record"
	default:
		return ""
	}
}

func compactManagedNotice(decision reconcile.ManagedPathDecision) string {
	if decision.Kind() == reconcile.ManagedPathRecord {
		return "Managed files unchanged."
	}
	if decision.RemovesAdditionalEntries() {
		return skillTreeRemovalNotice + "."
	}
	return ""
}
