package vber

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var moneyRe = regexp.MustCompile(`^(-)?(\d+)(?:\.(\d{1,9}))?$`)

// ToNanoUSD parses a USD decimal string (a cost, balance or price) into integer nano-dollars:
// ToNanoUSD("1.3955") == 1395500000. Sum amounts this way; never with floats.
func ToNanoUSD(amount string) (int64, error) {
	m := moneyRe.FindStringSubmatch(strings.TrimSpace(amount))
	if m == nil {
		return 0, fmt.Errorf("vber: not a USD amount: %q", amount)
	}
	whole, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil || whole > 9_223_372_035 {
		return 0, fmt.Errorf("vber: USD amount out of range: %q", amount)
	}
	frac, _ := strconv.ParseInt((m[3] + "000000000")[:9], 10, 64)
	v := whole*1_000_000_000 + frac
	if m[1] != "" {
		v = -v
	}
	return v, nil
}

// FormatUSD formats nano-dollars like the platform: 4 decimals, rounded up to the next $0.0001.
func FormatUSD(nano int64) string {
	const step = 100_000
	units := nano / step
	if nano%step != 0 && nano > 0 {
		units++
	}
	sign := ""
	if units < 0 {
		sign, units = "-", -units
	}
	return fmt.Sprintf("%s%d.%04d", sign, units/10_000, units%10_000)
}
