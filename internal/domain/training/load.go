// Package training holds the rules for loads, exercise names, and progress.
package training

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Load is a weight in hundredths of a kilogram, so 47.5 kg is 4750.
type Load int

// ErrLoad is a load that is not a number from 0 to 999.99.
var ErrLoad = errors.New("load must be a number from 0 to 999.99")

var loadShape = regexp.MustCompile(`^(\d{1,3})(?:[.,](\d{1,2}))?$`)

// ParseLoad reads 47.5 and 47,5 as the same load.
func ParseLoad(value string) (Load, error) {
	parts := loadShape.FindStringSubmatch(strings.TrimSpace(value))
	if parts == nil {
		return 0, ErrLoad
	}
	whole, _ := strconv.Atoi(parts[1])
	cents, _ := strconv.Atoi((parts[2] + "00")[:2])
	return Load(whole*100 + cents), nil
}

// String writes the load with a dot and no trailing zeros.
func (l Load) String() string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%d.%02d", l/100, l%100), "0"), ".")
}

// Key makes "Squat" and " squat" one exercise. The name itself is kept for display.
func Key(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}
