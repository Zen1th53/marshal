package settingscatalog

import "slices"

// Decider says who may choose the value of a setting. The zero value is
// unspecified and gives nobody a right.
type Decider string

const (
	// DeciderAuto is chosen by Marshal from measured data.
	DeciderAuto Decider = "auto"
	// DeciderAutoOwner is chosen by Marshal until the owner sets a value; the
	// owner's value then wins.
	DeciderAutoOwner Decider = "auto-owner"
	// DeciderOwner is chosen by the owner only. Marshal may suggest a value.
	DeciderOwner Decider = "owner"
	// DeciderFixed is fixed by the constitution or by the edition.
	DeciderFixed Decider = "fixed"
	// DeciderInternal is internal wiring: fixed, and not shown as a setting.
	DeciderInternal Decider = "internal"
)

// Automatic reports whether Marshal may choose the value by itself. It does not
// say that a particular change is allowed; see Policy.Compare.
func (d Decider) Automatic() bool { return d == DeciderAuto || d == DeciderAutoOwner }

// OwnerChooses reports whether the owner may set the value.
func (d Decider) OwnerChooses() bool { return d == DeciderAutoOwner || d == DeciderOwner }

// ZeroMeaning says what an explicit 0 does. The zero value is unspecified: the
// effect of a 0 is then unknown.
type ZeroMeaning string

const (
	// ZeroReset returns to the default, as in a worker limit.
	ZeroReset ZeroMeaning = "reset"
	// ZeroNone allows none, as in a rework limit.
	ZeroNone ZeroMeaning = "none"
	// ZeroStop stops and waits for the owner, as in a fresh session retry limit.
	ZeroStop ZeroMeaning = "stop"
	// ZeroUnlimited removes the limit, as in an infrastructure retry limit.
	ZeroUnlimited ZeroMeaning = "unlimited"
	// ZeroDisabled switches the protection off, as in a timeout or a cooldown.
	ZeroDisabled ZeroMeaning = "disabled"
)

// Direction says which way a number becomes less protective. The zero value is
// unspecified: different numbers cannot be compared.
type Direction string

const (
	// HigherWeaker suits limits and timeouts: a higher number allows more.
	HigherWeaker Direction = "higher"
	// LowerWeaker suits waits such as a cooldown: a shorter wait protects less.
	LowerWeaker Direction = "lower"
)

// Range bounds the explicit numbers of a setting, both ends included. A nil end
// is open. A 0 follows ZeroMeaning instead, and a negative number is never valid.
type Range struct {
	Min, Max *int64
}

// Contains reports whether n is within the range.
func (r Range) Contains(n int64) bool {
	return (r.Min == nil || n >= *r.Min) && (r.Max == nil || n <= *r.Max)
}

type valueKind uint8

const (
	valueUnknown valueKind = iota
	valueUnset
	valueNumber
	valueText
)

// PolicyValue is one side of a change. The zero value is unknown, which is
// neither unset nor 0.
type PolicyValue struct {
	kind   valueKind
	number int64
	text   string
}

// UnsetValue is a setting with no value of its own; its default applies.
func UnsetValue() PolicyValue { return PolicyValue{kind: valueUnset} }

// NumberValue is an explicit number, 0 included.
func NumberValue(n int64) PolicyValue { return PolicyValue{kind: valueNumber, number: n} }

// TextValue is an explicit choice or name. An empty one is invalid; a setting
// left blank is UnsetValue.
func TextValue(s string) PolicyValue { return PolicyValue{kind: valueText, text: s} }

// Effect says what a change does to the protection a setting gives. The zero
// value is unknown.
type Effect string

const (
	// EffectUnknown means a value, a default or a rule is missing or invalid.
	EffectUnknown Effect = ""
	// EffectSame means both values act alike.
	EffectSame Effect = "same"
	// EffectStronger means the change only makes things stricter.
	EffectStronger Effect = "stronger"
	// EffectWeaker means the change only makes things less strict.
	EffectWeaker Effect = "weaker"
	// EffectMixed means some settings of one change get stricter and others
	// less strict.
	EffectMixed Effect = "mixed"
	// EffectIncomparable means the values differ and have no order, as two
	// model names.
	EffectIncomparable Effect = "incomparable"
)

// KeepsProtection reports whether the change is known not to weaken anything.
// Unknown, mixed and incomparable changes do not qualify.
func (e Effect) KeepsProtection() bool { return e == EffectSame || e == EffectStronger }

// Policy describes who decides a setting and how two of its values compare.
type Policy struct {
	Decider Decider
	Range   Range
	Zero    ZeroMeaning
	// Weaker orders numbers.
	Weaker Direction
	// Choices orders text values from the strictest to the weakest. Leave it
	// empty for names that have no order.
	Choices []string
	// Default applies to an unset value, and to a 0 that means reset.
	Default PolicyValue
}

// strength is what a value does once defaults and the meaning of 0 are applied.
type strength struct {
	off   bool // no limit or protection is left, whatever the direction
	value PolicyValue
}

// Compare returns the effect of changing a setting from one value to another.
// It compares what the values do, not how they are written: a worker limit going
// from 2 to a 0 that restores 4 is weaker.
func (p Policy) Compare(from, to PolicyValue) Effect {
	a, ok := p.resolve(from)
	if !ok {
		return EffectUnknown
	}
	b, ok := p.resolve(to)
	if !ok {
		return EffectUnknown
	}
	switch {
	case a == b:
		return EffectSame
	case len(p.Choices) > 0:
		return ordered(slices.Index(p.Choices, a.value.text) < slices.Index(p.Choices, b.value.text))
	case p.Weaker != HigherWeaker && p.Weaker != LowerWeaker:
		return EffectIncomparable
	case a.off || b.off:
		return ordered(b.off)
	case p.Weaker == HigherWeaker:
		return ordered(b.value.number > a.value.number)
	default:
		return ordered(b.value.number < a.value.number)
	}
}

func ordered(weaker bool) Effect {
	if weaker {
		return EffectWeaker
	}
	return EffectStronger
}

// resolve applies the default and the meaning of 0. It reports false when the
// value, or what it stands for, is missing or invalid.
func (p Policy) resolve(v PolicyValue) (strength, bool) {
	if v.kind == valueUnset || v == NumberValue(0) && p.Zero == ZeroReset {
		v = p.Default
		if v.kind == valueUnset || v == NumberValue(0) && p.Zero == ZeroReset {
			return strength{}, false // the default refers to itself
		}
	}
	switch v.kind {
	case valueNumber:
		if len(p.Choices) > 0 {
			return strength{}, false
		}
		if v.number == 0 {
			switch p.Zero {
			case ZeroNone, ZeroStop:
				return strength{value: v}, true
			case ZeroUnlimited, ZeroDisabled:
				return strength{off: true}, true
			}
			return strength{}, false
		}
		return strength{value: v}, v.number > 0 && p.Range.Contains(v.number)
	case valueText:
		if p.Weaker != "" || v.text == "" {
			return strength{}, false
		}
		return strength{value: v}, len(p.Choices) == 0 || slices.Contains(p.Choices, v.text)
	}
	return strength{}, false
}

// CombineEffects returns the effect of several changes made together, as in a
// preset. The order does not matter. No effects at all is unknown.
func CombineEffects(effects ...Effect) Effect {
	if len(effects) == 0 {
		return EffectUnknown
	}
	var stronger, weaker, incomparable bool
	for _, e := range effects {
		switch e {
		case EffectSame:
		case EffectStronger:
			stronger = true
		case EffectWeaker:
			weaker = true
		case EffectMixed:
			stronger, weaker = true, true
		case EffectIncomparable:
			incomparable = true
		default:
			return EffectUnknown
		}
	}
	switch {
	case incomparable:
		return EffectIncomparable
	case stronger && weaker:
		return EffectMixed
	case weaker:
		return EffectWeaker
	case stronger:
		return EffectStronger
	}
	return EffectSame
}
