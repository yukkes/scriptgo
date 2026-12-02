package rt

import "time"

// Date is a JavaScript Date backed by Go time.Time.
type Date struct {
	t time.Time
}

// NewDate implements new Date(...args).
func NewDate(args ...Value) *Date {
	if len(args) == 0 {
		return &Date{t: nowTime()}
	}
	if len(args) == 1 {
		switch x := args[0].(type) {
		case float64:
			ms := int64(x)
			return &Date{t: time.UnixMilli(ms)}
		case *Date:
			return &Date{t: x.t}
		case string:
			for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
				if parsed, err := time.Parse(layout, x); err == nil {
					return &Date{t: parsed}
				}
			}
		}
	}
	return &Date{t: nowTime()}
}

// DateNow is Date.now().
func DateNow() float64 { return float64(nowTime().UnixMilli()) }

func (d *Date) GetTime() float64         { return float64(d.t.UnixMilli()) }
func (d *Date) GetFullYear() float64     { return float64(d.t.Year()) }
func (d *Date) GetMonth() float64        { return float64(d.t.Month() - 1) }
func (d *Date) GetDate() float64         { return float64(d.t.Day()) }
func (d *Date) GetDay() float64          { return float64(d.t.Weekday()) }
func (d *Date) GetHours() float64        { return float64(d.t.Hour()) }
func (d *Date) GetMinutes() float64      { return float64(d.t.Minute()) }
func (d *Date) GetSeconds() float64      { return float64(d.t.Second()) }
func (d *Date) GetMilliseconds() float64 { return float64(d.t.Nanosecond() / 1e6) }
func (d *Date) ToISOString() string      { return d.t.UTC().Format("2006-01-02T15:04:05.000Z") }

// ToUTCString is date.toUTCString().
func (d *Date) ToUTCString() string { return d.t.UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT") }
func (d *Date) JSString() string         { return d.t.Format(time.RFC1123) }
