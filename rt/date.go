package rt

import (
	"math"
	"strings"
	"time"
)

// Date is a JavaScript Date: a time value in milliseconds since the epoch,
// read in local time by the get/set methods and in UTC by the UTC ones.
// An invalid date (new Date("x"), new Date(NaN)) has bad set.
type Date struct {
	t   time.Time
	bad bool
}

// maxTimeMs is the largest time value a Date holds (8.64e15).
const maxTimeMs = 8.64e15

func dateFromMs(ms float64) *Date {
	if math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > maxTimeMs {
		return &Date{bad: true}
	}
	return &Date{t: time.UnixMilli(int64(math.Trunc(ms)))}
}

// NewDate implements new Date(...args): now; a time value, date string or
// other Date; or year, month (0-based) and the rest in local time.
func NewDate(args ...Value) *Date {
	if len(args) == 0 {
		return &Date{t: nowTime()}
	}
	if len(args) == 1 {
		switch x := unwrapOpt(args[0]).(type) {
		case float64:
			return dateFromMs(x)
		case *Date:
			return &Date{t: x.t, bad: x.bad}
		case string:
			return dateFromMs(DateParse(x))
		case nil, UndefinedType:
			return &Date{bad: true}
		default:
			if s, ok := x.(string); ok {
				return dateFromMs(DateParse(s))
			}
			return dateFromMs(ToNumber(x))
		}
	}
	return dateFromMs(localTimeValue(dateFields(args)))
}

// dateFields reads year, month, day, hours, minutes, seconds, ms (missing
// day is 1, the rest 0); a year 0..99 is 1900+year.
func dateFields(args []Value) [7]float64 {
	f := [7]float64{0, 0, 1, 0, 0, 0, 0}
	for i := 0; i < len(args) && i < 7; i++ {
		f[i] = ToNumber(args[i])
	}
	if y := math.Trunc(f[0]); !math.IsNaN(y) && y >= 0 && y <= 99 {
		f[0] = 1900 + y
	}
	return f
}

func fieldsTime(f [7]float64, loc *time.Location) (float64, bool) {
	for _, x := range f {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return math.NaN(), false
		}
	}
	t := time.Date(int(f[0]), time.Month(int(f[1])+1), int(f[2]), int(f[3]), int(f[4]), int(f[5]), 0, loc)
	return float64(t.UnixMilli()) + math.Trunc(f[6]), true
}

func localTimeValue(f [7]float64) float64 { ms, _ := fieldsTime(f, time.Local); return ms }

// DateUTC is Date.UTC(year, month, ...).
func DateUTC(args ...Value) float64 {
	if len(args) == 0 {
		return math.NaN()
	}
	ms, _ := fieldsTime(dateFields(args), time.UTC)
	return ms
}

// DateNow is Date.now().
func DateNow() float64 { return float64(nowTime().UnixMilli()) }

func (d *Date) local() time.Time { return d.t.In(time.Local) }
func (d *Date) utc() time.Time   { return d.t.UTC() }

// get returns f of the date, or NaN for an invalid one.
func (d *Date) get(f func() float64) float64 {
	if d.bad {
		return math.NaN()
	}
	return f()
}

func (d *Date) GetTime() float64 { return d.get(func() float64 { return float64(d.t.UnixMilli()) }) }
func (d *Date) ValueOf() float64 { return d.GetTime() }
func (d *Date) GetFullYear() float64 {
	return d.get(func() float64 { return float64(d.local().Year()) })
}
func (d *Date) GetMonth() float64 { return d.get(func() float64 { return float64(d.local().Month() - 1) }) }
func (d *Date) GetDate() float64  { return d.get(func() float64 { return float64(d.local().Day()) }) }
func (d *Date) GetDay() float64   { return d.get(func() float64 { return float64(d.local().Weekday()) }) }
func (d *Date) GetHours() float64 { return d.get(func() float64 { return float64(d.local().Hour()) }) }
func (d *Date) GetMinutes() float64 {
	return d.get(func() float64 { return float64(d.local().Minute()) })
}
func (d *Date) GetSeconds() float64 {
	return d.get(func() float64 { return float64(d.local().Second()) })
}
func (d *Date) GetMilliseconds() float64 {
	return d.get(func() float64 { return float64(d.t.Nanosecond() / 1e6) })
}
func (d *Date) GetUTCFullYear() float64 { return d.get(func() float64 { return float64(d.utc().Year()) }) }
func (d *Date) GetUTCMonth() float64    { return d.get(func() float64 { return float64(d.utc().Month() - 1) }) }
func (d *Date) GetUTCDate() float64     { return d.get(func() float64 { return float64(d.utc().Day()) }) }
func (d *Date) GetUTCDay() float64      { return d.get(func() float64 { return float64(d.utc().Weekday()) }) }
func (d *Date) GetUTCHours() float64    { return d.get(func() float64 { return float64(d.utc().Hour()) }) }
func (d *Date) GetUTCMinutes() float64  { return d.get(func() float64 { return float64(d.utc().Minute()) }) }
func (d *Date) GetUTCSeconds() float64  { return d.get(func() float64 { return float64(d.utc().Second()) }) }
func (d *Date) GetUTCMilliseconds() float64 {
	return d.GetMilliseconds()
}

// GetTimezoneOffset is the local zone's offset from UTC in minutes, UTC
// minus local (-540 in Japan).
func (d *Date) GetTimezoneOffset() float64 {
	return d.get(func() float64 { _, off := d.local().Zone(); return float64(-off / 60) })
}

// set replaces fields from index from on (year 0 .. ms 6) of the date in
// loc and returns the new time value.
func (d *Date) set(loc *time.Location, from int, args []Value) float64 {
	if d.bad && from != 0 {
		return math.NaN()
	}
	t := d.t.In(loc)
	if d.bad {
		t = time.Unix(0, 0).In(loc)
	}
	f := [7]float64{float64(t.Year()), float64(t.Month() - 1), float64(t.Day()), float64(t.Hour()), float64(t.Minute()), float64(t.Second()), float64(t.Nanosecond() / 1e6)}
	for i, a := range args {
		if from+i < 7 {
			f[from+i] = ToNumber(a)
		}
	}
	ms, _ := fieldsTime(f, loc)
	nd := dateFromMs(ms)
	d.t, d.bad = nd.t, nd.bad
	return d.GetTime()
}

func (d *Date) SetTime(ms float64) float64 {
	nd := dateFromMs(ms)
	d.t, d.bad = nd.t, nd.bad
	return d.GetTime()
}
func (d *Date) SetFullYear(a ...Value) float64        { return d.set(time.Local, 0, a) }
func (d *Date) SetMonth(a ...Value) float64           { return d.set(time.Local, 1, a) }
func (d *Date) SetDate(a ...Value) float64            { return d.set(time.Local, 2, a) }
func (d *Date) SetHours(a ...Value) float64           { return d.set(time.Local, 3, a) }
func (d *Date) SetMinutes(a ...Value) float64         { return d.set(time.Local, 4, a) }
func (d *Date) SetSeconds(a ...Value) float64         { return d.set(time.Local, 5, a) }
func (d *Date) SetMilliseconds(a ...Value) float64    { return d.set(time.Local, 6, a) }
func (d *Date) SetUTCFullYear(a ...Value) float64     { return d.set(time.UTC, 0, a) }
func (d *Date) SetUTCMonth(a ...Value) float64        { return d.set(time.UTC, 1, a) }
func (d *Date) SetUTCDate(a ...Value) float64         { return d.set(time.UTC, 2, a) }
func (d *Date) SetUTCHours(a ...Value) float64        { return d.set(time.UTC, 3, a) }
func (d *Date) SetUTCMinutes(a ...Value) float64      { return d.set(time.UTC, 4, a) }
func (d *Date) SetUTCSeconds(a ...Value) float64      { return d.set(time.UTC, 5, a) }
func (d *Date) SetUTCMilliseconds(a ...Value) float64 { return d.set(time.UTC, 6, a) }

// ToISOString throws RangeError for an invalid date.
func (d *Date) ToISOString() string {
	if d.bad {
		Throw(&Error{Name: "RangeError", Message: "Invalid time value"})
	}
	t := d.utc()
	if y := t.Year(); y < 0 || y > 9999 {
		sign := "+"
		if y < 0 {
			sign, y = "-", -y
		}
		return sign + pad6(y) + t.Format("-01-02T15:04:05.000Z")
	}
	return t.Format("2006-01-02T15:04:05.000Z")
}

func pad6(y int) string {
	s := itoa(y)
	for len(s) < 6 {
		s = "0" + s
	}
	return s
}

func itoa(n int) string { return NumberToString(float64(n)) }

// ToJSON is null for an invalid date, else toISOString().
func (d *Date) ToJSON(_ ...Value) Value {
	if d.bad {
		return Null
	}
	return d.ToISOString()
}

const invalidDate = "Invalid Date"

func (d *Date) ToUTCString() string {
	if d.bad {
		return invalidDate
	}
	return d.utc().Format("Mon, 02 Jan 2006 15:04:05 GMT")
}

// zoneName is the long name V8 shows in toString for common zones, else
// the abbreviation.
func zoneName(t time.Time) string {
	abbr, _ := t.Zone()
	names := map[string]string{
		"JST": "Japan Standard Time", "UTC": "Coordinated Universal Time", "GMT": "Greenwich Mean Time",
		"KST": "Korean Standard Time", "CST": "China Standard Time", "IST": "India Standard Time",
		"EST": "Eastern Standard Time", "EDT": "Eastern Daylight Time", "PST": "Pacific Standard Time",
		"PDT": "Pacific Daylight Time", "CET": "Central European Standard Time", "CEST": "Central European Summer Time",
		"BST": "British Summer Time", "MST": "Mountain Standard Time", "MDT": "Mountain Daylight Time",
	}
	if n, ok := names[abbr]; ok {
		return n
	}
	return abbr
}

// ToDateString is "Sat Mar 28 2026".
func (d *Date) ToDateString() string {
	if d.bad {
		return invalidDate
	}
	return d.local().Format("Mon Jan 02 2006")
}

// ToTimeString is "14:32:05 GMT+0900 (Japan Standard Time)".
func (d *Date) ToTimeString() string {
	if d.bad {
		return invalidDate
	}
	t := d.local()
	return t.Format("15:04:05 GMT-0700") + " (" + zoneName(t) + ")"
}

// JSString is String(date): toDateString and toTimeString.
func (d *Date) JSString() string {
	if d.bad {
		return invalidDate
	}
	return d.ToDateString() + " " + d.ToTimeString()
}

// ToLocaleDateString, ToLocaleTimeString and ToLocaleString are the en-US
// forms ("3/28/2026", "2:32:05 PM"); locales and options are not read.
func (d *Date) ToLocaleDateString(_ ...Value) string {
	if d.bad {
		return invalidDate
	}
	return d.local().Format("1/2/2006")
}

func (d *Date) ToLocaleTimeString(_ ...Value) string {
	if d.bad {
		return invalidDate
	}
	return d.local().Format("3:04:05 PM")
}

func (d *Date) ToLocaleString(_ ...Value) string {
	if d.bad {
		return invalidDate
	}
	return d.ToLocaleDateString() + ", " + d.ToLocaleTimeString()
}

var dateMethods = map[string]bool{
	"getTime": true, "valueOf": true, "getFullYear": true, "getMonth": true, "getDate": true, "getDay": true,
	"getHours": true, "getMinutes": true, "getSeconds": true, "getMilliseconds": true, "getTimezoneOffset": true,
	"getUTCFullYear": true, "getUTCMonth": true, "getUTCDate": true, "getUTCDay": true, "getUTCHours": true,
	"getUTCMinutes": true, "getUTCSeconds": true, "getUTCMilliseconds": true, "toISOString": true, "toJSON": true,
	"toUTCString": true, "toString": true, "toDateString": true, "toTimeString": true, "toLocaleString": true,
	"toLocaleDateString": true, "toLocaleTimeString": true, "setTime": true,
}

func (d *Date) HasMethod(name string) bool {
	return dateMethods[name] || strings.HasPrefix(name, "set") && dateSetter(name) != nil
}

func dateSetter(name string) func(*Date, ...Value) float64 {
	switch name {
	case "setFullYear":
		return (*Date).SetFullYear
	case "setMonth":
		return (*Date).SetMonth
	case "setDate":
		return (*Date).SetDate
	case "setHours":
		return (*Date).SetHours
	case "setMinutes":
		return (*Date).SetMinutes
	case "setSeconds":
		return (*Date).SetSeconds
	case "setMilliseconds":
		return (*Date).SetMilliseconds
	case "setUTCFullYear":
		return (*Date).SetUTCFullYear
	case "setUTCMonth":
		return (*Date).SetUTCMonth
	case "setUTCDate":
		return (*Date).SetUTCDate
	case "setUTCHours":
		return (*Date).SetUTCHours
	case "setUTCMinutes":
		return (*Date).SetUTCMinutes
	case "setUTCSeconds":
		return (*Date).SetUTCSeconds
	case "setUTCMilliseconds":
		return (*Date).SetUTCMilliseconds
	}
	return nil
}

// CallMethod calls a Date method on a date held as a dynamic value.
func (d *Date) CallMethod(name string, args ...Value) (Value, bool) {
	if f := dateSetter(name); f != nil {
		return f(d, args...), true
	}
	switch name {
	case "getTime", "valueOf":
		return d.GetTime(), true
	case "getFullYear":
		return d.GetFullYear(), true
	case "getMonth":
		return d.GetMonth(), true
	case "getDate":
		return d.GetDate(), true
	case "getDay":
		return d.GetDay(), true
	case "getHours":
		return d.GetHours(), true
	case "getMinutes":
		return d.GetMinutes(), true
	case "getSeconds":
		return d.GetSeconds(), true
	case "getMilliseconds", "getUTCMilliseconds":
		return d.GetMilliseconds(), true
	case "getTimezoneOffset":
		return d.GetTimezoneOffset(), true
	case "getUTCFullYear":
		return d.GetUTCFullYear(), true
	case "getUTCMonth":
		return d.GetUTCMonth(), true
	case "getUTCDate":
		return d.GetUTCDate(), true
	case "getUTCDay":
		return d.GetUTCDay(), true
	case "getUTCHours":
		return d.GetUTCHours(), true
	case "getUTCMinutes":
		return d.GetUTCMinutes(), true
	case "getUTCSeconds":
		return d.GetUTCSeconds(), true
	case "toISOString":
		return d.ToISOString(), true
	case "toJSON":
		return d.ToJSON(), true
	case "toUTCString":
		return d.ToUTCString(), true
	case "toString":
		return d.JSString(), true
	case "toDateString":
		return d.ToDateString(), true
	case "toTimeString":
		return d.ToTimeString(), true
	case "toLocaleString":
		return d.ToLocaleString(args...), true
	case "toLocaleDateString":
		return d.ToLocaleDateString(args...), true
	case "toLocaleTimeString":
		return d.ToLocaleTimeString(args...), true
	case "setTime":
		var ms float64 = math.NaN()
		if len(args) > 0 {
			ms = ToNumber(args[0])
		}
		return d.SetTime(ms), true
	}
	return nil, false
}
