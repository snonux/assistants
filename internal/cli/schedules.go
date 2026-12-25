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

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
)

// `assistants schedules`: the scheduled tasks of API level 3 (docs/API.md,
// "Schedules"). A schedule sends a bot a prompt at set times; each run
// is a new chat, which shows up as unread (`assistants unread`).

const schedulesUsage = `usage:
  assistants schedules [bot] [--json]      list (all bots without a name)
  assistants schedules add <bot> --rule "daily 07:30" [--title T] [--keep N] [--model M] [--thinking L] [--deepresearch] [--disabled] <prompt…>
  assistants schedules edit <bot> <id> [--title T] [--rule R] [--keep N] [--model M] [--thinking L] [--deepresearch] [--prompt P]
  assistants schedules run <bot> <id> [--no-wait]   run it now and wait for the result
  assistants schedules runs <bot> <id> [--json]     its past runs, newest first
  assistants schedules on|off <bot> <id>
  assistants schedules rm <bot> <id>
rules: ` + client.RuleExamples + `
(clock times are in the server's time zone, which the list names; <id> may be the title)
--model is an id of ` + "`assistants models`" + `; without it a task runs with the model its bot has
at that time. --model "" (or --model default) on edit goes back to that.
--deepresearch runs a web research report. Use --deepresearch=false to turn it off.
--thinking is off, minimal, low, medium or high; without it a task runs with the
thinking level its bot has at that time. --thinking "" (or default) on edit goes
back to that. --thinking off is a level, not the default.`

// scheduleVerbs are the subcommands; any other first word is a bot.
var scheduleVerbs = []string{"add", "edit", "rm", "run", "runs", "on", "off"}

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
	c, info, err := level3()
	if err != nil {
		return err
	}
	if len(args) == 0 || !slices.Contains(scheduleVerbs, args[0]) {
		return listSchedules(c, args, stdout, stderr)
	}
	switch args[0] {
	case "add":
		return addSchedule(c, info, args[1:], stdout, stderr)
	case "edit":
		return editSchedule(c, info, args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("schedules "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	noWait := fs.Bool("no-wait", false, "run: do not wait for the result")
	asJSON := fs.Bool("json", false, "runs: print the server's answer as JSON")
	words, err := parseInterleaved(fs, args[1:])
	if err != nil {
		return err
	}
	s, list, err := oneSchedule(c, words)
	if err != nil {
		return err
	}
	switch args[0] {
	case "runs":
		if !info.Supports(5) {
			return client.ErrTooOld5 // it keeps the last run only, which the list shows
		}
		return scheduleRuns(c, s, list.Zone(), *asJSON, stdout)
	case "rm":
		if err := c.DeleteSchedule(s.Bot, s.ID); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "deleted", oneLine(s.ID)+".", "The chats its runs made stay.")
		return nil
	case "run":
		return runScheduleNow(c, s, !*noWait, stdout)
	}
	return switchSchedule(c, s, args[0] == "on", list.Zone(), stdout)
}

// oneSchedule finds the schedule the words "<bot> <id>" name, and the
// list it is in (for the zone its times are said in).
func oneSchedule(c *client.Client, words []string) (*client.Schedule, *client.ScheduleList, error) {
	if len(words) != 2 {
		return nil, nil, usagef(schedulesUsage)
	}
	bot, err := oneBot(c, words[0])
	if err != nil {
		return nil, nil, err
	}
	list, err := c.Schedules(bot.ID)
	if err != nil {
		return nil, nil, err
	}
	s, err := client.FindSchedule(list.Schedules, words[1])
	return s, list, err
}

// taskModel reads --model for a server that may be too old to have
// one: given is whether the flag was set at all. A model that would be
// dropped without a word is an error; going back to the default on a
// server that knows nothing else is not.
func taskModel(info *client.Info, typed string, given bool) (model string, send bool, err error) {
	if !given {
		return "", false, nil
	}
	model = client.TaskModel(typed)
	if !info.Supports(5) {
		if model != "" {
			return "", false, client.ErrNoTaskModel
		}
		return "", false, nil
	}
	return model, true, nil
}

// taskThinking reads --thinking for a server that may be too old to
// have one: given is whether the flag was set at all. A level that
// would be dropped without a word is an error; going back to the
// default on a server that knows nothing else is not.
func taskThinking(info *client.Info, typed string, given bool) (thinking string, send bool, err error) {
	if !given {
		return "", false, nil
	}
	thinking = client.TaskThinking(typed)
	if !info.Supports(7) {
		if thinking != "" {
			return "", false, client.ErrNoTaskThinking
		}
		return "", false, nil
	}
	return thinking, true, nil
}

// putScheduleChoices adds --model and --thinking to an edit when they
// were named, refusing a choice an older server would drop.
func putScheduleChoices(info *client.Info, fs *flag.FlagSet, fields map[string]any, model, thinking string) error {
	m, send, err := taskModel(info, model, flagGiven(fs, "model"))
	if err != nil {
		return err
	}
	if send {
		fields["model"] = m
	}
	th, sendThinking, err := taskThinking(info, thinking, flagGiven(fs, "thinking"))
	if err != nil {
		return err
	}
	if sendThinking {
		fields["thinking"] = th
	}
	return nil
}

// flagGiven reports whether a flag was set on the command line: for
// --model, "" is a value (the bot's default) and not "no flag".
func flagGiven(fs *flag.FlagSet, name string) bool {
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == name })
	return given
}

// editSchedule is `schedules edit <bot> <id> [--title T] [--rule R]
// [--keep N] [--model M] [--prompt P]`: only what is named changes.
func editSchedule(c *client.Client, info *client.Info, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("schedules edit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	title := fs.String("title", "", "names the chats of the runs")
	ruleText := fs.String("rule", "", "when it runs: "+client.RuleExamples)
	keep := fs.Int("keep", 0, "how many result chats are kept (1 to 500)")
	model := fs.String("model", "", `the model the runs use; "" or "default": the bot's`)
	deep := fs.Bool("deepresearch", false, "run as /deepresearch (requires web access)")
	thinking := fs.String("thinking", "", `the thinking level the runs use; "" or "default": the bot's`)
	prompt := fs.String("prompt", "", "what the bot is asked each time")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	fields := map[string]any{}
	for name, value := range map[string]any{"title": *title, "keep": *keep, "prompt": *prompt} {
		if flagGiven(fs, name) {
			fields[name] = value
		}
	}
	if flagGiven(fs, "rule") {
		rule, rerr := client.ParseRule(*ruleText)
		if rerr != nil {
			return usagef("--rule: " + rerr.Error())
		}
		fields["rule"] = rule
	}
	if err := putScheduleChoices(info, fs, fields, *model, *thinking); err != nil {
		return err
	}
	if len(fields) == 0 && !flagGiven(fs, "deepresearch") && !flagGiven(fs, "model") && !flagGiven(fs, "thinking") {
		return usagef("nothing to change: name --title, --rule, --keep, --model, --thinking, --deepresearch or --prompt")
	}
	s, list, err := oneSchedule(c, words)
	if err != nil {
		return err
	}
	if err := editTaskPrompt(fields, s.Prompt, *deep, flagGiven(fs, "deepresearch")); err != nil {
		return err
	}
	got, err := c.UpdateSchedule(s.Bot, s.ID, fields)
	if err != nil {
		return err
	}
	got.BotName = first(got.BotName, s.BotName)
	got.BotRole = first(got.BotRole, s.BotRole)
	fmt.Fprintln(stdout, scheduleRow(*got, list.Zone()))
	return nil
}

// A replacement question keeps the existing mode unless the caller
// explicitly switches it off. A typed slash command still works.
func editTaskPrompt(fields map[string]any, old string, deep, given bool) error {
	text, supplied := fields["prompt"].(string)
	if !given && !supplied {
		return nil
	}
	if !supplied {
		text = old
	}
	if !given {
		_, active := client.SplitResearch(old)
		_, typed := client.SplitResearch(text)
		deep = active || typed
	}
	if question, _ := client.SplitResearch(text); strings.TrimSpace(question) == "" {
		return usagef("the task needs a question")
	}
	fields["prompt"] = client.ResearchPrompt(text, deep)
	return nil
}

// scheduleRuns is `schedules runs <bot> <id>`: one line per run the
// server remembers, newest first.
func scheduleRuns(c *client.Client, s *client.Schedule, zone *time.Location, asJSON bool, stdout io.Writer) error {
	runs, err := c.ScheduleRuns(s.Bot, s.ID)
	if err != nil {
		return err
	}
	if asJSON {
		if runs == nil {
			runs = []client.ScheduleRun{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"runs": runs})
	}
	for _, r := range runs {
		fmt.Fprintln(stdout, runRow(r, zone))
	}
	return nil
}

// runRow is one past run: when, how it went, the model, how long it
// took, its chat (or that it is gone), and why when it did not work.
func runRow(r client.ScheduleRun, zone *time.Location) string {
	chat := first(oneLine(r.Chat), "-")
	if r.ChatDeleted {
		chat = "(chat deleted)"
	}
	row := fmt.Sprintf("%s  %-7s  %s  %s  %s", r.At.In(zone).Format(scheduleTime), oneLine(r.Status),
		first(oneLine(r.Model), "-"), first(r.Took(), "-"), chat)
	if r.Error != "" {
		row += "  " + oneLine(r.Error)
	}
	return row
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
// server's words, the next and the last run, what it is, and its model
// when it has one of its own (none: the bot's, which is not repeated
// on every line).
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
	row := fmt.Sprintf("%s  %s  %s  %s  next %s  last %s  %s", oneLine(s.ID), oneLine(bots.Label(s.BotName, s.BotRole)), state, oneLine(s.Summary),
		next, lastRunText(s, zone), oneLine(first(s.Title, clipWords(s.Prompt, 60))))
	if s.RunningChat != "" {
		row += "  chat " + oneLine(s.RunningChat) // where it can be watched
	}
	if s.Model != "" {
		row += "  model " + oneLine(s.Model)
	}
	if _, deep := client.SplitResearch(s.Prompt); deep {
		row += "  deep research"
	}
	if s.Thinking != "" {
		row += "  thinking " + oneLine(s.Thinking)
	}
	return row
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
// [--model M] [--disabled] <prompt…>`. The rule is typed as words and converted
// here; the server checks it again and its error names the fix.
func addSchedule(c *client.Client, info *client.Info, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("schedules add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	title := fs.String("title", "", "names the chats of the runs")
	ruleText := fs.String("rule", "", "when it runs: "+client.RuleExamples)
	keep := fs.Int("keep", 0, "how many result chats are kept (1 to 500; default 30)")
	disabled := fs.Bool("disabled", false, "make it switched off")
	model := fs.String("model", "", "the model the runs use (default: the bot's, as it is at that time)")
	deep := fs.Bool("deepresearch", false, "run as /deepresearch (requires web access)")
	thinking := fs.String("thinking", "", "the thinking level the runs use (default: the bot's, as it is at that time)")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	taskModel, _, err := taskModel(info, *model, flagGiven(fs, "model"))
	if err != nil {
		return err
	}
	taskLevel, _, err := taskThinking(info, *thinking, flagGiven(fs, "thinking"))
	if err != nil {
		return err
	}
	if len(words) < 2 {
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
	text := strings.Join(words[1:], " ")
	if question, _ := client.SplitResearch(text); strings.TrimSpace(question) == "" {
		return usagef("the task needs a question")
	}
	req := client.NewSchedule{Title: *title, Prompt: text, Rule: rule, Keep: *keep, Model: taskModel, Thinking: taskLevel}
	if flagGiven(fs, "deepresearch") {
		req.Prompt = client.ResearchPrompt(req.Prompt, *deep)
	}
	if *disabled {
		off := false
		req.Enabled = &off
	}
	s, err := c.CreateSchedule(bot.ID, req)
	if err != nil {
		return err
	}
	list, _ := c.Schedules(bot.ID) // only for the zone the next run is said in
	fmt.Fprintln(stdout, addedText(s, list))
	return nil
}

// addedText says what was made: its id, the rule in the server's
// words, the next run, and the model when it has one of its own.
func addedText(s *client.Schedule, list *client.ScheduleList) string {
	next := "switched off"
	if s.NextRun != nil && list != nil {
		next = "next run " + s.NextRun.In(list.Zone()).Format(scheduleTime)
	}
	if s.Model != "" {
		next += ", model " + oneLine(s.Model)
	}
	if _, deep := client.SplitResearch(s.Prompt); deep {
		next += ", deep research"
	}
	if s.Thinking != "" {
		next += ", thinking " + oneLine(s.Thinking)
	}
	return fmt.Sprintf("%s  %s, %s", oneLine(s.ID), oneLine(s.Summary), next)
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
