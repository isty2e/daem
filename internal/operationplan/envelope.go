package operationplan

import "fmt"

// RouteWork is one already-classified host-route or relation action.
// InvokesHost takes precedence over Promotion on the same item.
type RouteWork struct {
	PinChange   bool
	InvokesHost bool
	Global      bool
	Promotion   bool
}

// DelegateWork is one already-classified delegate action.
type DelegateWork struct {
	SchedulesAttempt bool
	Blocked          bool
}

// Demand is the multidimensional semantic reservation projection. The State
// Barrier lowers it with selected path shape and platform facts.
type Demand struct {
	effectDemand
	descendantPath string
}

// EnsureCalls returns reserved first-incarnation establishment count.
func (demand Demand) EnsureCalls() int { return demand.ensureCalls }

// BarrierValidationCalls returns reserved complete barrier checks.
func (demand Demand) BarrierValidationCalls() int { return demand.barrierValidationCalls }

// StateDirValidationCalls returns reserved StateDir-only identity checks.
func (demand Demand) StateDirValidationCalls() int { return demand.stateDirValidationCalls }

// DescendantPath returns the selected descendant persistence path, if any.
func (demand Demand) DescendantPath() string { return demand.descendantPath }

// DescendantBindings returns reserved descendant authority bindings.
func (demand Demand) DescendantBindings() int { return demand.descendantBindings }

// DescendantValidations returns reserved descendant identity validations.
func (demand Demand) DescendantValidations() int { return demand.descendantValidations }

// DescendantFileCommits returns reserved descendant file publications.
func (demand Demand) DescendantFileCommits() int { return demand.descendantFileCommits }

// Empty reports whether the demand authorizes no StateDir or descendant work.
func (demand Demand) Empty() bool { return demand == (Demand{}) }

// Covers reports whether a plan fits an existing reservation's capacity and descendant.
// It does not authorize a change of scheduled effects.
func (demand Demand) Covers(required Demand) bool {
	return (required.descendantPath == "" || required.descendantPath == demand.descendantPath) &&
		demand.ensureCalls >= required.ensureCalls &&
		demand.barrierValidationCalls >= required.barrierValidationCalls &&
		demand.stateDirValidationCalls >= required.stateDirValidationCalls &&
		demand.descendantBindings >= required.descendantBindings &&
		demand.descendantValidations >= required.descendantValidations &&
		demand.descendantFileCommits >= required.descendantFileCommits
}

func checkedAdd(left int, right int) (int, error) {
	if left < 0 || right < 0 || left > int(^uint(0)>>1)-right {
		return 0, fmt.Errorf("operationplan: effect demand overflows")
	}
	return left + right, nil
}

func checkedMul(value int, multiplier int) (int, error) {
	if value < 0 || multiplier < 0 || value != 0 && multiplier > int(^uint(0)>>1)/value {
		return 0, fmt.Errorf("operationplan: effect demand overflows")
	}
	return value * multiplier, nil
}
