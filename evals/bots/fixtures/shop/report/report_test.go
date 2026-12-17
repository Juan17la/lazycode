package report

import "testing"

func TestCSV(t *testing.T) {
	sales := []Sale{{SKU: "tea", Qty: 3, Cents: 450}}
	for name, got := range map[string]string{"daily": DailyCSV(sales), "weekly": WeeklyCSV(sales), "monthly": MonthlyCSV(sales)} {
		want := "period,sku,qty,amount\n" + name + ",tea,3,13.50\n"
		if got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
