package cloud

import (
	"encoding/json"
	"math"
	"testing"
)

func TestBillOverviewLineCurrency(t *testing.T) {
	for _, tc := range []struct {
		name, site, data, code string
		want                   float64
		fail                   bool
	}{
		{"line currency", "china", `{"Items":{"Item":[{"Currency":"USD","PaymentCurrency":"CNY","PretaxAmount":"1.23"},{"Currency":"USD","PretaxAmount":0.004}]}}`, "USD", 1.234, false},
		{"international fallback", "international", `{"Items":{"Item":[{"PretaxAmount":4.5}]}}`, "USD", 4.5, false},
		{"explicit currency", "international", `{"Currency":"CNY","TotalCost":3.71}`, "CNY", 3.71, false},
		{"zero", "china", `{"TotalCost":0,"TotalAmount":300}`, "CNY", 0, false},
		{"empty month", "international", `{"Items":{"Item":[]}}`, "USD", 0, false},
		{"malformed", "china", `{}`, "", 0, true},
		{"bad item", "china", `{"Items":{"Item":[{"Currency":"CNY","PretaxAmount":null}]}}`, "", 0, true},
		{"mixed", "china", `{"Items":{"Item":[{"Currency":"CNY","PretaxAmount":4},{"Currency":"USD","PretaxAmount":1}]}}`, "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data map[string]any
			if err := json.Unmarshal([]byte(tc.data), &data); err != nil {
				t.Fatal(err)
			}
			n, c, err := billOverviewTotal(map[string]any{"Data": data}, tc.site)
			if (err != nil) != tc.fail || c != tc.code || math.Abs(n-tc.want) > 1e-9 {
				t.Fatalf("%v %s %v", n, c, err)
			}
		})
	}
}
