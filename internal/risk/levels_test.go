package risk_test

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/slipgraph/slipgraph/internal/risk"
)

const oneDay = 1440

func days(n int) *int             { return &n }
func date(t time.Time) *time.Time { return &t }

// Every figure shown for a task, worked out by hand.
func TestImpactFigures(t *testing.T) {
	plan := risk.Plan{Start: day(0), LaunchDue: date(day(12)), Tasks: []risk.Task{
		{ID: "A", Start: day(0), Due: day(4), EstimateMinutes: 2 * oneDay},
		{ID: "B", Start: day(3), Due: day(9), EstimateMinutes: oneDay},
		{ID: "C", Start: day(0), Due: day(11), EstimateMinutes: 10 * oneDay},
		{ID: "D", Start: day(0), Due: day(7), EstimateMinutes: oneDay, Milestone: true},
		{ID: "E", Start: day(0), Due: day(30), EstimateMinutes: 2 * oneDay, ReportedDelayDays: 4},
	}, Dependencies: []risk.Dependency{{TaskID: "B", BlockerID: "A"}, {TaskID: "D", BlockerID: "B"}}}
	got, e := risk.Analyze(plan, &risk.Change{TaskID: "A", DelayDays: days(3)})
	if e != nil {
		t.Fatal(e)
	}
	want := risk.Assessment{AlgorithmVersion: "calendar-fs-cpm-v1", BaselineFinish: day(10), ForecastFinish: day(10), CriticalPath: []string{"C"}, Tasks: []risk.Impact{
		{TaskID: "A", BaselineStart: day(0), BaselineFinish: day(2), EarliestStart: day(0), EarliestFinish: day(5), SlipMinutes: 3 * oneDay, SlackConsumedMinutes: 2 * oneDay, RemainingSlackMinutes: -oneDay, Affected: true, Risk: risk.High},
		{TaskID: "B", BaselineStart: day(3), BaselineFinish: day(4), EarliestStart: day(5), EarliestFinish: day(6), SlipMinutes: 2 * oneDay, SlackConsumedMinutes: 2 * oneDay, RemainingSlackMinutes: 3 * oneDay, Affected: true, Risk: risk.Medium},
		{TaskID: "C", BaselineStart: day(0), BaselineFinish: day(10), EarliestStart: day(0), EarliestFinish: day(10), RemainingSlackMinutes: oneDay, Critical: true, Risk: risk.None},
		{TaskID: "D", BaselineStart: day(4), BaselineFinish: day(5), EarliestStart: day(6), EarliestFinish: day(7), SlipMinutes: 2 * oneDay, SlackConsumedMinutes: 2 * oneDay, Milestone: true, Affected: true, Risk: risk.Medium},
		{TaskID: "E", BaselineStart: day(0), BaselineFinish: day(2), EarliestStart: day(0), EarliestFinish: day(6), SlipMinutes: 4 * oneDay, SlackConsumedMinutes: 4 * oneDay, RemainingSlackMinutes: 6 * oneDay, Affected: true, Risk: risk.Medium},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestRiskWhenTheLaunchIsLate(t *testing.T) {
	// Launch is due on day 4. Task L alone already needs until day 10.
	long := risk.Task{ID: "L", Start: day(0), Due: day(30), EstimateMinutes: 10 * oneDay}
	for _, c := range []struct {
		name string
		task risk.Task
		want risk.Level
	}{
		{"on schedule", risk.Task{Start: day(0), Due: day(30), EstimateMinutes: 2 * oneDay}, risk.None},
		{"delayed but not the bottleneck", risk.Task{Start: day(0), Due: day(30), EstimateMinutes: 2 * oneDay, ReportedDelayDays: 1}, risk.Medium},
		{"delayed and the bottleneck", risk.Task{Start: day(0), Due: day(30), EstimateMinutes: 10 * oneDay, ReportedDelayDays: 1}, risk.High},
		{"the bottleneck without a delay", risk.Task{Start: day(0), Due: day(30), EstimateMinutes: 11 * oneDay}, risk.None},
		{"past its own date without a delay", risk.Task{Start: day(0), Due: day(1), EstimateMinutes: 2 * oneDay}, risk.High},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.task.ID = "T"
			got, e := risk.Analyze(risk.Plan{Start: day(0), LaunchDue: date(day(4)), Tasks: []risk.Task{long, c.task}}, nil)
			if e != nil {
				t.Fatal(e)
			}
			if got.Tasks[1].Risk != c.want {
				t.Fatalf("risk %q, want %q", got.Tasks[1].Risk, c.want)
			}
		})
	}
}

func TestMovedDueDateIsTheNewTarget(t *testing.T) {
	plan := risk.Plan{Start: day(0), LaunchDue: date(day(30)), Tasks: []risk.Task{
		{ID: "M", Start: day(0), Due: day(3), EstimateMinutes: 2 * oneDay, Milestone: true},
		{ID: "N", Start: day(0), Due: day(1), EstimateMinutes: 2 * oneDay, Milestone: true},
	}}
	got, e := risk.Analyze(plan, &risk.Change{TaskID: "M", NewDue: date(day(8))})
	if e != nil {
		t.Fatal(e)
	}
	m, n := got.Tasks[0], got.Tasks[1]
	if !m.EarliestFinish.Equal(day(8)) || m.MilestoneSlipMinutes != 0 || m.RemainingSlackMinutes != 0 || m.Risk != risk.Medium {
		t.Errorf("moved task: %+v", m)
	}
	if n.MilestoneSlipMinutes != oneDay || n.Risk != risk.High {
		t.Errorf("other task: %+v", n)
	}
}

func TestCriticalPathTiesAreStable(t *testing.T) {
	three := func(id string) risk.Task {
		return risk.Task{ID: id, Start: day(0), Due: day(9), EstimateMinutes: 3 * oneDay}
	}
	for _, c := range []struct {
		name string
		plan risk.Plan
		want []string
	}{
		{"equal blockers", risk.Plan{Tasks: []risk.Task{three("Z"), three("Y"), three("X")}, Dependencies: []risk.Dependency{{TaskID: "Z", BlockerID: "Y"}, {TaskID: "Z", BlockerID: "X"}}}, []string{"X", "Z"}},
		{"equal final tasks", risk.Plan{Tasks: []risk.Task{three("Q"), three("P")}}, []string{"P"}},
		{"blocker ends on the planned start", risk.Plan{Tasks: []risk.Task{three("X"), {ID: "Z", Start: day(3), Due: day(9), EstimateMinutes: oneDay}}, Dependencies: []risk.Dependency{{TaskID: "Z", BlockerID: "X"}}}, []string{"X", "Z"}},
		{"blocker ends before the planned start", risk.Plan{Tasks: []risk.Task{three("X"), {ID: "Z", Start: day(4), Due: day(9), EstimateMinutes: oneDay}}, Dependencies: []risk.Dependency{{TaskID: "Z", BlockerID: "X"}}}, []string{"Z"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.plan.Start = day(0)
			got, e := risk.Analyze(c.plan, nil)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(got.CriticalPath, c.want) {
				t.Fatalf("path %v, want %v", got.CriticalPath, c.want)
			}
		})
	}
}

func TestPlanLimits(t *testing.T) {
	year := func(y int) time.Time { return time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC) }
	one := risk.Task{ID: "T", Start: day(0), Due: day(1), EstimateMinutes: 1}
	for _, c := range []struct {
		name string
		edit func(*risk.Plan, *risk.Task)
		ok   bool
	}{
		{"plain", func(*risk.Plan, *risk.Task) {}, true},
		{"no plan start", func(p *risk.Plan, _ *risk.Task) { p.Start = time.Time{} }, false},
		{"plan starts in 1969", func(p *risk.Plan, _ *risk.Task) { p.Start = year(1969) }, false},
		{"plan starts in 1970", func(p *risk.Plan, _ *risk.Task) { p.Start = year(1970) }, true},
		{"launch in 1969", func(p *risk.Plan, _ *risk.Task) { p.LaunchDue = date(year(1969)) }, false},
		{"launch in 9999", func(p *risk.Plan, _ *risk.Task) { p.LaunchDue = date(year(9999)) }, true},
		{"launch in 10000", func(p *risk.Plan, _ *risk.Task) { p.LaunchDue = date(year(10000)) }, false},
		{"no task id", func(_ *risk.Plan, k *risk.Task) { k.ID = "" }, false},
		{"task starts in 1969", func(_ *risk.Plan, k *risk.Task) { k.Start = year(1969) }, false},
		{"task due in 10000", func(_ *risk.Plan, k *risk.Task) { k.Due = year(10000) }, false},
		{"due on the start", func(_ *risk.Plan, k *risk.Task) { k.Due = day(0) }, true},
		{"due before the start", func(_ *risk.Plan, k *risk.Task) { k.Start = day(2) }, false},
		{"no estimate", func(_ *risk.Plan, k *risk.Task) { k.EstimateMinutes = 0 }, false},
		{"milestone without estimate", func(_ *risk.Plan, k *risk.Task) { k.EstimateMinutes = 0; k.Milestone = true }, true},
		{"milestone with negative estimate", func(_ *risk.Plan, k *risk.Task) { k.EstimateMinutes = -1; k.Milestone = true }, false},
		{"ten year estimate", func(_ *risk.Plan, k *risk.Task) { k.EstimateMinutes = 5256000 }, true},
		{"estimate over ten years", func(_ *risk.Plan, k *risk.Task) { k.EstimateMinutes = 5256001 }, false},
		{"negative reported delay", func(_ *risk.Plan, k *risk.Task) { k.ReportedDelayDays = -1 }, false},
		{"ten year reported delay", func(_ *risk.Plan, k *risk.Task) { k.ReportedDelayDays = 3650 }, true},
		{"reported delay over ten years", func(_ *risk.Plan, k *risk.Task) { k.ReportedDelayDays = 3651 }, false},
		{"completed in 1969", func(_ *risk.Plan, k *risk.Task) { k.CompletedAt = date(year(1969)) }, false},
		{"finishes after 9999", func(_ *risk.Plan, k *risk.Task) {
			k.Start, k.Due, k.EstimateMinutes = year(9999), year(9999), 5256000
		}, false},
		{"100000 tasks", func(p *risk.Plan, _ *risk.Task) { p.Tasks = many(99999) }, true},
		{"100001 tasks", func(p *risk.Plan, _ *risk.Task) { p.Tasks = many(100000) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			plan, task := risk.Plan{Start: day(0)}, one
			c.edit(&plan, &task)
			plan.Tasks = append(plan.Tasks, task)
			if _, e := risk.Analyze(plan, nil); (e == nil) != c.ok || (e != nil && !errors.Is(e, risk.ErrInvalidGraph)) {
				t.Fatalf("accepted=%v (%v), want %v", e == nil, e, c.ok)
			}
		})
	}
}

func many(n int) []risk.Task {
	tasks := make([]risk.Task, n)
	for i := range tasks {
		tasks[i] = risk.Task{ID: strconv.Itoa(i), Start: day(0), Due: day(1), EstimateMinutes: 1}
	}
	return tasks
}

func TestChangeLimits(t *testing.T) {
	plan := risk.Plan{Start: day(0), Tasks: []risk.Task{{ID: "T", Start: day(0), Due: day(1), EstimateMinutes: 1}}}
	for _, c := range []struct {
		name   string
		change risk.Change
		ok     bool
	}{
		{"no delay", risk.Change{TaskID: "T", DelayDays: days(0)}, true},
		{"ten years", risk.Change{TaskID: "T", DelayDays: days(3650)}, true},
		{"over ten years", risk.Change{TaskID: "T", DelayDays: days(3651)}, false},
		{"negative", risk.Change{TaskID: "T", DelayDays: days(-1)}, false},
		{"unknown task", risk.Change{TaskID: "X", DelayDays: days(1)}, false},
		{"nothing", risk.Change{TaskID: "T"}, false},
		{"delay and date", risk.Change{TaskID: "T", DelayDays: days(1), NewDue: date(day(2))}, false},
		{"date in 1969", risk.Change{TaskID: "T", NewDue: date(time.Date(1969, 1, 1, 0, 0, 0, 0, time.UTC))}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, e := risk.Analyze(plan, &c.change); (e == nil) != c.ok {
				t.Fatalf("accepted=%v (%v), want %v", e == nil, e, c.ok)
			}
		})
	}
}
