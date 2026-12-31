// Copyright (c) 2015-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package utils

import (
	"strings"
	"time"
)

// NowSeconds returns the current Unix timestamp in seconds.
func NowSeconds() int64 {
	return time.Now().Unix()
}

// NowMillis returns the current Unix timestamp in milliseconds.
func NowMillis() int64 {
	return time.Now().UnixMilli()
}

func UnixMillis(t time.Time) int64 {
	return t.UnixMilli()
}

func TimeFromMillis(millis int64) time.Time {
	return time.UnixMilli(millis)
}

func StartOfDay(t time.Time) time.Time {
	year, month, day := t.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, t.Location())
}

func EndOfDay(t time.Time) time.Time {
	year, month, day := t.Date()
	return time.Date(year, month, day, 23, 59, 59, 999999999, t.Location())
}

func Yesterday() time.Time {
	return time.Now().AddDate(0, 0, -1)
}

func Age(birthday time.Time) int {
	return AgeAt(birthday, time.Now())
}

// AgeAt returns the age in whole calendar years on the given date.
func AgeAt(birthday time.Time, date time.Time) int {
	age := date.Year() - birthday.Year()
	if date.Month() < birthday.Month() || (date.Month() == birthday.Month() && date.Day() < birthday.Day()) {
		age--
	}
	return age
}

// UnixSecondsAfter returns the Unix timestamp in seconds after the given duration.
func UnixSecondsAfter(d time.Duration) int64 {
	return time.Now().Add(d).Unix()
}

const businessTimeLayout = "20060102150405.000"
const businessTimeSecondsLength = len("20060102150405")

// ParseBusinessTime interprets a compact business timestamp in location.
// Invalid timestamps and missing locations return the zero time.
func ParseBusinessTime(value string, location *time.Location) time.Time {
	if location == nil || len(value) != len(businessTimeLayout)-1 {
		return time.Time{}
	}
	withSeparator := value[:businessTimeSecondsLength] + "." + value[businessTimeSecondsLength:]
	parsed, err := time.ParseInLocation(businessTimeLayout, withSeparator, location)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func FormatBusinessMillis(millis int64, location *time.Location) string {
	return FormatBusinessTime(TimeFromMillis(millis).In(location))
}

func FormatBusinessTime(t time.Time) string {
	formatted := t.Format(businessTimeLayout)
	wholeSeconds, milliseconds, _ := strings.Cut(formatted, ".")
	return wholeSeconds + milliseconds
}

// AgeFromMillis calculates age from a Unix timestamp in milliseconds.
func AgeFromMillis(birthMillis int64) int32 {
	return int32(Age(TimeFromMillis(birthMillis)))
}
