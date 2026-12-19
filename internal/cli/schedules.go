package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/snonux/assistants/internal/client"
)

// `assistants schedules`: the scheduled tasks of API level 3 (docs/API.md,
// "Schedules"). A schedule sends a bot a prompt at set times; each run
// is a new chat, which shows up as unread (`assistants unread`).

const schedulesUsage = `usage:
  assistants schedules [bot] [--json]      list (all bots without a name)
  assistants schedules add <bot> --rule "daily 07:30" [--title T] [--keep N] [--disabled] <prompt…>
  assistants schedules run <bot> <id> [--no-wait]   run it now and wait for the result
  assistants schedules on|off <bot> <id>
  assistants schedules rm <bot> <id>
rules: ` + client.RuleExamples + `
(clock times are in the server's time zone, which the list names; <id> may be the title)`

// scheduleVerbs are the subcommands; any other first word is a bot.
var scheduleVerbs = []string{"add", "rm", "run", "on", "off"}

// The pace and patience of `schedules run`; tests shorten them.
var (
	schedulePoll    = 2 * time.Second
	scheduleMaxWait = 30 * time.Minute // a run's own timeout is 15 by default, and it may wait its turn
)

// level3 connects and checks that the server has what 0.4.1 added.
func level3() (*client.Client, *client.Info, error) {
	c, err := connect()
	if err != nil {
		return nil, nil, err
	}
	info, err := c.Info()
	if err != nil {
		return nil, nil, err
	}
	if !info.Supports(3) {
		return nil, nil, client.ErrTooOld3
	}
	return c, info, nil
}

// runSchedules is `assistants schedules …`.
func runSchedules(args []string, stdout, stderr io.Writer) error {
	c, _, err := level3()
	if err != nil {
		return err
	}
	if len(args) == 0 || !slices.Contains(scheduleVerbs, args[0]) {
		return listSchedules(c, args, stdout, stderr)
	}
	if args[0] == "add" {
		return addSchedule(c, args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("schedules "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	noWait := fs.Bool("no-wait", false, "run: do not wait for the result")
	words, err := parseInterleaved(fs, args[1:])
	if err != nil {
		return err
	}
	if len(words) != 2 {
		return usagef(schedulesUsage)
	}
	bot, err := oneBot(c, words[0])
	if err != nil {
		return err
	}
	list, err := c.Schedules(bot.ID)
	if err != nil {
		return err
	}
	s, err := client.FindSchedule(list.Schedules, words[1])
	if err != nil {
		return err
	}
	switch args[0] {
	case "rm":
		if err := c.DeleteSchedule(bot.ID, s.ID); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "deleted", oneLine(s.ID)+".", "The chats its runs made stay.")
		return nil
	case "run":
		return runScheduleNow(c, s, !*noWait, stdout)
	}
	return switchSchedule(c, s, args[0] == "on", list.Zone(), stdout)
}

// switchSchedule is `schedules on|off`.
func switchSchedule(c *client.Client, s *client.Schedule, on bool, zone *time.Location, stdout io.Writer) error {
	got, err := c.UpdateSchedule(s.Bot, s.ID, map[string]any{"enabled": on})
	if err != nil {
		return err
	}
	if got.Enabled && got.NextRun != nil {
		fmt.Fprintln(stdout, "on, next run", got.NextRun.In(zone).Format(scheduleTime))
		return nil
	}
	fmt.Fprintln(stdout, map[bool]string{true: "on", false: "off"}[got.Enabled])
	return nil
}

// scheduleTime is how the lists write a moment; the zone's name ends it.
const scheduleTime = "2006-01-02 15:04 MST"

// listSchedules is `assistants schedules [bot] [--json]`.
func listSchedules(c *client.Client, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("schedules", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the server's answer as JSON")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(words) > 1 {
		return usagef(schedulesUsage)
	}
	var list *client.ScheduleList
	if len(words) == 1 {
		bot, berr := oneBot(c, words[0])
		if berr != nil {
			return berr
		}
		list, err = c.Schedules(bot.ID)
	} else {
		list, err = c.AllSchedules()
	}
	if err != nil {
		return err
	}
	if *asJSON {
		if list.Schedules == nil {
			list.Schedules = []client.Schedule{} // "[]", not null, for whoever reads it
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(list)
	}
	zone := list.Zone()
	for _, s := range list.Schedules {
		fmt.Fprintln(stdout, scheduleRow(s, zone))
	}
	return nil
}

// scheduleRow is one line of the list: id, bot, state, the rule in the
// server's words, the next and the last run, and what it is.
func scheduleRow(s client.Schedule, zone *time.Location) string {
	state := "on "
	switch {
	case s.Running:
		state = "run"
	case !s.Enabled:
		state = "off"
	}
	next := "-"
	if s.NextRun != nil {
		next = s.NextRun.In(zone).Format(scheduleTime)
	}
	return fmt.Sprintf("%s  %s  %s  %s  next %s  last %s  %s", oneLine(s.ID), oneLine(s.BotName), state, oneLine(s.Summary),
		next, lastRunText(s, zone), oneLine(first(s.Title, clipWords(s.Prompt, 60))))
}

// lastRunText says how the last run went, and why when it did not.
func lastRunText(s client.Schedule, zone *time.Location) string {
	if s.LastRun == nil {
		return "-"
	}
	text := oneLine(s.LastRun.Status) + " " + s.LastRun.At.In(zone).Format(scheduleTime)
	if s.LastRun.Error != "" {
		text += " (" + oneLine(s.LastRun.Error) + ")"
	}
	if s.DisabledBy == "failures" {
		text += " [switched off after " + fmt.Sprint(s.Failures) + " failures]"
	}
	return text
}

// clipWords cuts a text to n runes for a row.
func clipWords(s string, n int) string {
	r := []rune(oneLine(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}

// addSchedule is `schedules add <bot> --rule "…" [--title T] [--keep N]
// [--disabled] <prompt…>`. The rule is typed as words and converted
// here; the server checks it again and its error names the fix.
func addSchedule(c *client.Client, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("schedules add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	title := fs.String("title", "", "names the chats of the runs")
	ruleText := fs.String("rule", "", "when it runs: "+client.RuleExamples)
	keep := fs.Int("keep", 0, "how many result chats are kept (1 to 500; default 30)")
	disabled := fs.Bool("disabled", false, "make it switched off")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(words) < 2 || strings.TrimSpace(strings.Join(words[1:], " ")) == "" {
		return usagef(schedulesUsage)
	}
	if *ruleText == "" {
		return usagef("the schedule needs --rule: " + client.RuleExamples)
	}
	rule, err := client.ParseRule(*ruleText)
	if err != nil {
		return usagef("--rule: " + err.Error())
	}
	if *keep < 0 || *keep > 500 {
		return usagef("--keep is a number from 1 to 500")
	}
	bot, err := oneBot(c, words[0])
	if err != nil {
		return err
	}
	req := client.NewSchedule{Title: *title, Prompt: strings.Join(words[1:], " "), Rule: rule, Keep: *keep}
	if *disabled {
		off := false
		req.Enabled = &off
	}
	s, err := c.CreateSchedule(bot.ID, req)
	if err != nil {
		return err
	}
	list, _ := c.Schedules(bot.ID) // only for the zone the next run is said in
	next := "switched off"
	if s.NextRun != nil && list != nil {
		next = "next run " + s.NextRun.In(list.Zone()).Format(scheduleTime)
	}
	fmt.Fprintf(stdout, "%s  %s, %s\n", oneLine(s.ID), oneLine(s.Summary), next)
	return nil
}

// runScheduleNow starts a run outside the plan and, unless told not
// to, waits until it is over: the answer of the route does not.
func runScheduleNow(c *client.Client, s *client.Schedule, wait bool, stdout io.Writer) error {
	if _, err := c.RunSchedule(s.Bot, s.ID); err != nil {
		if client.IsBusy(err) {
			return errors.New("the schedule is already running or waiting for its turn")
		}
		return err
	}
	if !wait {
		fmt.Fprintln(stdout, "started")
		return nil
	}
	deadline := time.Now().Add(scheduleMaxWait)
	for {
		time.Sleep(schedulePoll)
		list, err := c.Schedules(s.Bot)
		if err != nil {
			return err
		}
		got, err := client.FindSchedule(list.Schedules, s.ID)
		if err != nil {
			return errors.New("the schedule was deleted while it ran")
		}
		if !got.Running {
			return reportRun(got, stdout)
		}
		if time.Now().After(deadline) {
			return errors.New("still running: see `assistants schedules` later")
		}
	}
}

// reportRun prints how the run went; a run that was not ok is an error
// (and the exit code says so to a script).
func reportRun(s *client.Schedule, stdout io.Writer) error {
	run := s.LastRun
	if run == nil {
		return errors.New("the run left no result")
	}
	if run.Status != "ok" {
		return fmt.Errorf("the run ended as %s: %s", run.Status, first(run.Error, "the server gave no reason"))
	}
	fmt.Fprintf(stdout, "ok  chat %s  (assistants bots show %s %s)\n", oneLine(run.Chat), oneLine(s.Bot), oneLine(run.Chat))
	return nil
}
