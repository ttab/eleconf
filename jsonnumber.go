package eleconf

import (
	"fmt"
	"math/big"
	"strings"
)

// maxPlainDigits bounds how many digits a canonical number is written with
// before it switches to exponent form, so that a short text like 1e400
// stays short, and a long exponent never expands into a long text.
const maxPlainDigits = 64

// canonicalNumber answers the canonical text of a JSON number, exactly:
// equal values written differently ("1", "1.0", "10e-1") answer the same
// text, and no value is rounded. A number whose plain decimal form needs at
// most maxPlainDigits digits is written in that form (an integer stays an
// integer, 0.5 stays 0.5); any other as "<d>[.<ddd>]e<exp>".
func canonicalNumber(text string) (string, error) {
	s := text

	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}

	mantissa, expText, hasExp := strings.Cut(strings.ToLower(s), "e")

	intPart, fracPart, _ := strings.Cut(mantissa, ".")

	if intPart == "" || !allDigits(intPart) || !allDigits(fracPart) {
		return "", fmt.Errorf("invalid JSON number %q", text)
	}

	// value = digits × 10^exp
	exp := new(big.Int)

	if hasExp {
		expText = strings.TrimPrefix(expText, "+")

		_, ok := exp.SetString(expText, 10)
		if !ok {
			return "", fmt.Errorf("invalid JSON number %q", text)
		}
	}

	digits := intPart + fracPart
	exp.Sub(exp, big.NewInt(int64(len(fracPart))))

	trimmed := strings.TrimRight(digits, "0")
	exp.Add(exp, big.NewInt(int64(len(digits)-len(trimmed))))

	digits = strings.TrimLeft(trimmed, "0")

	if digits == "" {
		return "0", nil
	}

	sign := ""
	if neg {
		sign = "-"
	}

	// A whole number that fits in maxPlainDigits is written plainly.
	if exp.Sign() >= 0 && exp.IsInt64() &&
		int64(len(digits))+exp.Int64() <= maxPlainDigits {
		return sign + digits + strings.Repeat("0", int(exp.Int64())), nil
	}

	// A fraction that fits in maxPlainDigits is written plainly too.
	if exp.Sign() < 0 && exp.IsInt64() && -exp.Int64() <= maxPlainDigits &&
		len(digits) <= maxPlainDigits {
		point := len(digits) + int(exp.Int64())

		if point > 0 {
			return sign + digits[:point] + "." + digits[point:], nil
		}

		return sign + "0." + strings.Repeat("0", -point) + digits, nil
	}

	// Otherwise scientific form with one digit before the point:
	// value = d.ddd × 10^(exp + len(digits) - 1).
	sciExp := new(big.Int).Add(exp, big.NewInt(int64(len(digits)-1)))

	out := sign + digits[:1]
	if len(digits) > 1 {
		out += "." + digits[1:]
	}

	return out + "e" + sciExp.String(), nil
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}
