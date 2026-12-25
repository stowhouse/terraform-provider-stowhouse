package provider

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/attr/xattr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// DurationType is a string attribute holding a stowhouse duration: a Go
// duration ("90s", "1h30m") optionally preceded by whole days ("7d",
// "1d12h"), or "0". The server answers durations in Go's form ("7d" comes
// back as "168h0m0s"), so two values are equal when they parse to the same
// length, and the configured spelling is kept in state.
type DurationType struct {
	basetypes.StringType
}

var (
	_ basetypes.StringTypable                    = DurationType{}
	_ basetypes.StringValuableWithSemanticEquals = DurationValue{}
	_ xattr.ValidateableAttribute                = DurationValue{}
)

// Equal reports whether o is a DurationType.
func (t DurationType) Equal(o attr.Type) bool {
	_, ok := o.(DurationType)
	return ok
}

func (t DurationType) String() string { return "DurationType" }

// ValueFromString wraps a string value.
func (t DurationType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return DurationValue{StringValue: in}, nil
}

// ValueFromTerraform wraps a Terraform string.
func (t DurationType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	v, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	s, ok := v.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T", v)
	}
	return DurationValue{StringValue: s}, nil
}

// ValueType returns DurationValue.
func (t DurationType) ValueType(context.Context) attr.Value { return DurationValue{} }

// DurationValue is a value of DurationType.
type DurationValue struct {
	basetypes.StringValue
}

// Type returns DurationType.
func (v DurationValue) Type(context.Context) attr.Type { return DurationType{} }

// Equal compares the spelling; StringSemanticEquals compares the length.
func (v DurationValue) Equal(o attr.Value) bool {
	ov, ok := o.(DurationValue)
	return ok && v.StringValue.Equal(ov.StringValue)
}

// StringSemanticEquals reports whether both durations have the same length.
func (v DurationValue) StringSemanticEquals(_ context.Context, other basetypes.StringValuable) (bool, diag.Diagnostics) {
	o, ok := other.(DurationValue)
	if !ok {
		return false, nil
	}
	a, errA := parseDuration(v.ValueString())
	b, errB := parseDuration(o.ValueString())
	return errA == nil && errB == nil && a == b, nil
}

// ValidateAttribute refuses a value the server would not parse.
func (v DurationValue) ValidateAttribute(_ context.Context, req xattr.ValidateAttributeRequest, resp *xattr.ValidateAttributeResponse) {
	if v.IsNull() || v.IsUnknown() {
		return
	}
	if _, err := parseDuration(v.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid duration",
			err.Error()+`. Write a duration such as "90s", "1h30m", "7d" or "0".`)
	}
}

// parseDuration is stowhouse's config.ParseDuration: the syntax the server
// accepts.
func parseDuration(s string) (time.Duration, error) {
	if s == "0" {
		return 0, nil
	}
	daysText, rest, hasDays := strings.Cut(s, "d")
	if !hasDays {
		v, err := time.ParseDuration(s)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", s, err)
		}
		return v, nil
	}
	days, err := strconv.ParseUint(daysText, 10, 63)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: days must be a whole number before 'd'", s)
	}
	const day = 24 * time.Hour
	if days > uint64(math.MaxInt64/int64(day)) {
		return 0, fmt.Errorf("invalid duration %q: out of range", s)
	}
	total := time.Duration(days) * day
	if rest == "" {
		return total, nil
	}
	if rest[0] == '-' || rest[0] == '+' {
		return 0, fmt.Errorf("invalid duration %q: sign after days", s)
	}
	v, err := time.ParseDuration(rest)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", s, err)
	}
	if v > math.MaxInt64-total {
		return 0, fmt.Errorf("invalid duration %q: out of range", s)
	}
	return total + v, nil
}
