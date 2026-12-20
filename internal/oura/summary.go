package oura

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Keep free text, identifiers and dense time series out of model context.
var fields = map[string]string{
	"personal_info":            "age weight height biological_sex",
	"daily_activity":           "day timestamp score steps active_calories total_calories",
	"workout":                  "day activity calories distance intensity source start_datetime end_datetime",
	"daily_readiness":          "day score temperature_deviation temperature_trend_deviation",
	"daily_sleep":              "day score",
	"daily_stress":             "day stress_high recovery_high day_summary",
	"daily_spo2":               "day spo2_percentage breathing_disturbance_index",
	"daily_cardiovascular_age": "day vascular_age",
	"vO2_max":                  "day vo2_max",
	"sleep":                    "day type bedtime_start bedtime_end total_sleep_duration deep_sleep_duration rem_sleep_duration light_sleep_duration awake_time average_hrv lowest_heart_rate average_heart_rate average_breath efficiency latency",
}

type reading map[string]json.RawMessage

func project(endpoint string, row reading) reading {
	out := reading{}
	for _, k := range strings.Fields(fields[endpoint]) {
		if v, ok := row[k]; ok {
			out[k] = v
		}
	}
	return out
}

// Summary uses tomorrow as the upper bound so wake-day records survive
// exclusive end dates. Filter the rows too for inclusive endpoints.
func (c *Client) Summary(ctx context.Context, days int, today time.Time, health bool) (map[string]any, error) {
	if days < 1 || days > MaxDays {
		return nil, errors.New("invalid number of days")
	}
	start := today.AddDate(0, 0, 1-days).Format(time.DateOnly)
	end := today.AddDate(0, 0, 1).Format(time.DateOnly)
	out := map[string]any{"start_date": start, "through": today.Format(time.DateOnly)}
	endpoints := []string{"daily_activity", "workout"}
	if health {
		endpoints = summaryEndpoints
	}
	for _, endpoint := range endpoints {
		data, err := c.collection(ctx, endpoint, start, end)
		if err != nil {
			if err == responseError(http.StatusForbidden) {
				out[endpoint] = map[string]string{"error": "Oura denied access (403), check consent scopes"}
				continue
			}
			return nil, err
		}
		out[endpoint] = data
	}
	return out, nil
}

func (c *Client) collection(ctx context.Context, endpoint, start, end string) (any, error) {
	if endpoint == "personal_info" {
		body, err := c.Get(ctx, endpoint, nil)
		if err != nil {
			return nil, err
		}
		var row reading
		if err := json.Unmarshal(body, &row); err != nil {
			return nil, err
		}
		return project(endpoint, row), nil
	}
	q := url.Values{"start_date": {start}, "end_date": {end}}
	rows := []reading{}
	for page := 0; page < 10; page++ {
		body, err := c.Get(ctx, endpoint, q)
		if err != nil {
			return nil, err
		}
		var batch struct {
			Data []reading
			Next string `json:"next_token"`
		}
		if err := json.Unmarshal(body, &batch); err != nil || batch.Data == nil {
			return nil, errors.New("invalid Oura collection")
		}
		for _, row := range batch.Data {
			var day string
			if json.Unmarshal(row["day"], &day) != nil || day < start || day >= end {
				continue
			}
			rows = append(rows, project(endpoint, row))
		}
		if batch.Next == "" {
			return rows, nil
		}
		q.Set("next_token", batch.Next)
	}
	return nil, errors.New("too many Oura pages")
}
