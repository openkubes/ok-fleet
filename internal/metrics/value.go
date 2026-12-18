// Package metrics normalizes Kubernetes resource quantities and computes
// current-use ratios and coverage without rounding comparisons.
package metrics

import (
	"math/big"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
)

type State string

const (
	Valid   State = "valid"
	Missing State = "N/A"
	Unset   State = "unset"
	Partial State = "partial"
	Stale   State = "stale"
)

type Value struct {
	Number *big.Rat
	State  State
}

func status(state State) Value { return Value{State: state} }

func Quantity(raw string, fallback State) Value {
	if raw == "" || len(raw) > 64 {
		return status(fallback)
	}
	if i := strings.IndexAny(raw, "eE"); i >= 0 && i < len(raw)-1 && raw[i+1] != 'i' {
		exp, err := strconv.Atoi(raw[i+1:])
		if err != nil || exp < -30 || exp > 30 {
			return status(fallback)
		}
	}
	q, err := resource.ParseQuantity(raw)
	if err != nil || q.Sign() < 0 {
		return status(fallback)
	}
	n, ok := new(big.Rat).SetString(q.AsDec().String())
	if !ok {
		return status(fallback)
	}
	return Value{Number: n, State: Valid}
}

func (v Value) Current() bool { return v.State == Valid && v.Number != nil }

func (v Value) Positive() bool { return v.Current() && v.Number.Sign() > 0 }

func Ratio(numerator, denominator Value) Value {
	if numerator.Number == nil || !numerator.Current() && numerator.State != Stale {
		return status(numerator.State)
	}
	if !denominator.Positive() {
		return status(Unset)
	}
	result := new(big.Rat).Quo(numerator.Number, denominator.Number)
	return Value{Number: result.Mul(result, big.NewRat(100, 1)), State: numerator.State}
}

func sum(values []Value, missing State) Value {
	if len(values) == 0 {
		return status(missing)
	}
	total := new(big.Rat)
	for _, v := range values {
		if !v.Current() {
			return status(missing)
		}
		total.Add(total, v.Number)
	}
	return Value{Number: total, State: Valid}
}

func (v Value) Compare(w Value) int { return v.Number.Cmp(w.Number) }

func (v Value) Exceeds(n int64) bool {
	return v.Current() && v.Number.Cmp(big.NewRat(n, 1)) > 0
}

func (v Value) AtLeast(n int64) bool {
	return v.Current() && v.Number.Cmp(big.NewRat(n, 1)) >= 0
}

func (v Value) CPU() string { return v.display(1000, 1, "m", 0) }

func (v Value) Cores() string {
	text := v.display(1, 1, "", 3)
	if v.Number != nil && (v.Current() || v.State == Stale) {
		return strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}

func (v Value) GiB() string { return v.display(1, 1<<30, " GiB", 1) }

func (v Value) Memory() string {
	if v.Number != nil && (v.Current() || v.State == Stale) && v.Number.Cmp(big.NewRat(1<<30, 1)) >= 0 {
		return v.display(1, 1<<30, "Gi", 1)
	}
	return v.display(1, 1<<20, "Mi", 0)
}

func (v Value) Percent() string { return v.display(1, 1, "%", 0) }

func (v Value) display(numerator, denominator int64, unit string, decimals int) string {
	if v.Number == nil || !v.Current() && v.State != Stale {
		if v.State == "" {
			return string(Missing)
		}
		return string(v.State)
	}
	n := new(big.Rat).Mul(v.Number, big.NewRat(numerator, denominator))
	prefix := ""
	if v.State == Stale {
		prefix = "~"
	}
	return prefix + n.FloatString(decimals) + unit
}
