package readiness

import (
	"context"
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/filesnapshot"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

type configRead struct {
	document    aggregate.Document
	mode        os.FileMode
	unavailable observe.DocumentReadUnavailable
}

func nativeConfigReader(native []nativeAssessmentSources) (func(context.Context, string, int64) ([]byte, bool, error), error) {
	return assessmentConfigReader(native, nil)
}

func nativeConfigReads(native []nativeAssessmentSources) (map[string]configRead, error) {
	documents := make(map[string]configRead)
	if len(native) != 0 && native[0].input != nil && native[0].input.Documents != nil {
		batch := native[0].input.Documents
		for _, unavailable := range batch.Evidence().UnavailableDocuments() {
			for _, path := range unavailable.ReadPaths() {
				documents[path] = configRead{unavailable: unavailable.Reason()}
			}
		}
		for _, namespace := range batch.Evidence().Namespaces() {
			for _, alias := range namespace.Aliases() {
				document, _, observed := batch.Evidence().Document(alias.Address())
				if !observed {
					return nil, fmt.Errorf("configuration read requires its retained native document")
				}
				read := configRead{document: document}
				for _, path := range alias.ReadPaths() {
					documents[path] = read
				}
				if exact, present := namespace.Observation().Exact(); present {
					documents[exact.Key()] = read
				}
			}
		}
	}
	return documents, nil
}

func (read configRead) contents(maximumBytes int64) ([]byte, bool, error) {
	if read.unavailable != "" {
		return nil, false, read.unavailable
	}
	if maximumBytes <= 0 || read.document.ContentSize() > maximumBytes {
		return nil, false, filesnapshot.ErrLimitExceeded
	}
	return read.document.Content(), read.document.Exists(), nil
}

func assessmentConfigReader(native []nativeAssessmentSources, ordinary map[string]configRead) (func(context.Context, string, int64) ([]byte, bool, error), error) {
	documents, err := nativeConfigReads(native)
	if err != nil {
		return nil, err
	}
	if len(documents) == 0 && len(ordinary) == 0 {
		return nil, nil
	}
	return func(ctx context.Context, path string, maximumBytes int64) ([]byte, bool, error) {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if read, retained := documents[path]; retained {
			return read.contents(maximumBytes)
		}
		if read, retained := ordinary[path]; retained {
			return read.contents(maximumBytes)
		}
		return filesnapshot.ReadRegularFileContext(ctx, path, maximumBytes)
	}, nil
}
