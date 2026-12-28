package main

import (
	"errors"
	"math"
	"time"
)

// Discount windows apply only to cost estimates. Reservations always use
// the configured ceiling across all context bands and times of day.
type Band struct {
	StartUTC              int
	EndUTC                int
	MaxInput              int64
	Input, Cached, Output float64
}

func (b Band) matches(at int64, input int64) bool {
	if b.MaxInput > 0 && input > b.MaxInput {
		return false
	}
	hour := time.Unix(at, 0).UTC().Hour()
	if b.StartUTC > b.EndUTC {
		return hour >= b.StartUTC || hour < b.EndUTC
	}
	return hour >= b.StartUTC && hour < b.EndUTC
}
func (m Model) validateBands() error {
	for _, b := range m.Bands {
		if !m.Manual || m.Tier != "paid" || b.StartUTC < 0 || b.StartUTC > 23 || b.EndUTC < 0 || b.EndUTC > 24 || b.StartUTC == b.EndUTC || b.MaxInput < 0 || b.Input <= 0 || b.Output <= 0 || b.Cached < 0 || b.Input > m.Price.Input || b.Cached > m.Price.Cached || b.Output > m.Price.Output {
			return errors.New("discount bands require manual paid rates, valid UTC hours and rates within the configured ceiling")
		}
	}
	return nil
}
func (m Model) estimate(e *Event) float64 {
	for _, b := range m.Bands {
		if b.matches(e.At, e.Input) {
			e.Rate.Input = b.Input
			e.Rate.Output = b.Output
			e.Rate.Cached = b.Cached
			break
		}
	}
	cost := float64(e.Input-e.Cached)*e.Rate.Input + float64(e.Cached)*e.Rate.Cached + float64(e.Output)*e.Rate.Output
	return math.Ceil(cost*1000) / 1e9
}
