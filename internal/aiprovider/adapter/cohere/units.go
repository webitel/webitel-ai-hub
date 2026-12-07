package cohere

import "math"

// count reads an optional vendor number (Cohere reports counts as JSON numbers
// that may be fractional). A missing, negative or non-finite value is 0.
func count(p *float64) int64 {
	if p == nil || *p < 0 || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return 0
	}

	return int64(*p)
}
