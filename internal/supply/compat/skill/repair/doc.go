// Package repair plans and replays deterministic skill compatibility repairs
// against verified copies of artifacts.
//
// It consumes and produces the immutable recipe without owning its grammar. It must
// not fetch sources, edit manifests, build locks, mutate host outputs, decide
// apply plans, or render CLI guidance.
package repair
