// Package report writes sales reports as CSV.
package report

import (
	"fmt"
	"strings"
)

// Sale is one sold line.
type Sale struct {
	SKU   string
	Qty   int
	Cents int64
}

// DailyCSV is the daily report.
func DailyCSV(sales []Sale) string {
	var b strings.Builder
	b.WriteString("period,sku,qty,amount\n")
	for _, s := range sales {
		amount := fmt.Sprintf("%d.%02d", s.Cents*int64(s.Qty)/100, s.Cents*int64(s.Qty)%100)
		b.WriteString("daily," + s.SKU + "," + fmt.Sprint(s.Qty) + "," + amount + "\n")
	}
	return b.String()
}

// WeeklyCSV is the weekly report.
func WeeklyCSV(sales []Sale) string {
	var b strings.Builder
	b.WriteString("period,sku,qty,amount\n")
	for _, s := range sales {
		amount := fmt.Sprintf("%d.%02d", s.Cents*int64(s.Qty)/100, s.Cents*int64(s.Qty)%100)
		b.WriteString("weekly," + s.SKU + "," + fmt.Sprint(s.Qty) + "," + amount + "\n")
	}
	return b.String()
}

// MonthlyCSV is the monthly report.
func MonthlyCSV(sales []Sale) string {
	var b strings.Builder
	b.WriteString("period,sku,qty,amount\n")
	for _, s := range sales {
		total := s.Cents * int64(s.Qty)
		amount := fmt.Sprintf("%d.%02d", total/100, total%100)
		b.WriteString("monthly," + s.SKU + "," + fmt.Sprint(s.Qty) + "," + amount + "\n")
	}
	return b.String()
}
