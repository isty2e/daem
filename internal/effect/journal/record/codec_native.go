package record

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/journal/recovery"

	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	"github.com/isty2e/daem/internal/realization/aggregate"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type recoveryStateAuthority struct {
	StatefileAuthority pathAuthorityDTO `json:"statefile_authority"`
	ManifestPath       string           `json:"manifest_path"`
}

type Native struct {
	treeBaseline recovery.TreeBaseline
	record       nativeRuntimeRecord
	manifest     nativeRootReference
	roots        []nativeRoot
	namespace    nativeNamespaceFacts
	owner        stateauthority.Authority
	before       durable.Snapshot
	after        durable.Snapshot
}

func decodeNativeJournalRecord(ctx context.Context, content []byte, codec durable.SnapshotCodec) (Native, error) {
	if ctx == nil {
		return Native{}, fmt.Errorf("native journal context is required")
	}
	if err := ctx.Err(); err != nil {
		return Native{}, err
	}
	if int64(len(content)) > MaximumBytes {
		return Native{}, fmt.Errorf("native journal exceeds the journal byte envelope")
	}
	version, err := jsonstrict.ValidateVersionedObject(content, "native recovery journal", MaximumJSONDepth)
	if err != nil {
		return Native{}, err
	}
	if version != NativeVersion {
		return Native{}, UnsupportedVersion(version)
	}
	if err := requireRecoveryJSONFields(content, "native journal", "version", "purpose", "operation_id", "operation", "created_at", "state_authority", "entries", "statefile_before", "statefile_after", "claim_transitions", "provisional_acquire_intents", "removal_intents", "manifest_root", "roots", "document_groups"); err != nil {
		return Native{}, err
	}
	var record nativeJournalRecord
	if err := decodeRecoveryJSONStrict(content, &record); err != nil {
		return Native{}, err
	}
	return record.reconstruct(ctx, codec)
}

func validateNativeOrdinaryEntries(entries []recoveryEntry) error {
	for _, entry := range entries {
		subject, err := entry.Subject.canonical()
		if err != nil {
			return err
		}
		if id, backed := topologyprojection.EntityID(subject); backed && id.Kind() == entity.KindAgentConfig {
			return fmt.Errorf("native whole-file state cannot be encoded as a legacy entry")
		}
		if entry.Aggregate != nil {
			contract, err := entry.Aggregate.canonical()
			if err != nil {
				return err
			}
			if _, native := aggregate.AgentConfigSyntaxForCodec(contract.CodecContractID()); native {
				return fmt.Errorf("native keys cannot be encoded as a legacy entry")
			}
		}
	}
	return nil
}

func (record *recoveryStateAuthority) UnmarshalJSON(content []byte) error {
	if record == nil {
		return fmt.Errorf("state authority destination is nil")
	}
	if err := requireDocumentEvidenceFields(content, "statefile_authority", "manifest_path"); err != nil {
		return err
	}
	type wire recoveryStateAuthority
	var decoded wire
	if err := decodeRecoveryJSONStrict(content, &decoded); err != nil {
		return err
	}
	*record = recoveryStateAuthority(decoded)
	return nil
}

func (record recoveryStateAuthority) canonical() (stateauthority.Authority, error) {
	exact, err := canonicalPathAuthority(record.StatefileAuthority)
	if err != nil {
		return stateauthority.Authority{}, err
	}
	return stateauthority.New(exact, record.ManifestPath)
}
