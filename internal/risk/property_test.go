package risk_test

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/slipgraph/slipgraph/internal/risk"
	"pgregory.net/rapid"
)

var planStart = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

func day(n int) time.Time { return planStart.AddDate(0, 0, n) }

// drawPlan builds any valid plan. Tasks only wait for lower-numbered tasks, so it
// never has a cycle.
func drawPlan(t *rapid.T) risk.Plan {
	plan := risk.Plan{Start: planStart}
	if rapid.Bool().Draw(t, "has launch date") {
		due := day(rapid.IntRange(0, 60).Draw(t, "launch"))
		plan.LaunchDue = &due
	}
	for i := range rapid.IntRange(1, 8).Draw(t, "tasks") {
		start := rapid.IntRange(0, 20).Draw(t, "start")
		task := risk.Task{ID: "t" + strconv.Itoa(i), Start: day(start), Due: day(start + rapid.IntRange(0, 20).Draw(t, "length")), EstimateMinutes: int64(rapid.IntRange(1, 10*24*60).Draw(t, "estimate")), Milestone: rapid.Bool().Draw(t, "milestone"), ReportedDelayDays: rapid.IntRange(0, 5).Draw(t, "reported delay")}
		if rapid.IntRange(0, 4).Draw(t, "completed") == 0 {
			done := day(rapid.IntRange(0, 40).Draw(t, "completed on"))
			task.CompletedAt = &done
		}
		if rapid.IntRange(0, 4).Draw(t, "pinned") == 0 {
			finish := day(rapid.IntRange(0, 40).Draw(t, "not before"))
			task.FinishNotBefore = &finish
		}
		plan.Tasks = append(plan.Tasks, task)
		for j := range i {
			if rapid.IntRange(0, 2).Draw(t, "depends") == 0 {
				plan.Dependencies = append(plan.Dependencies, risk.Dependency{TaskID: task.ID, BlockerID: "t" + strconv.Itoa(j)})
			}
		}
	}
	return plan
}

func analyze(t *rapid.T, plan risk.Plan, change *risk.Change) risk.Assessment {
	result, e := risk.Analyze(plan, change)
	if e != nil {
		t.Fatal(e)
	}
	return result
}

var rank = map[risk.Level]int{risk.None: 0, risk.Low: 1, risk.Medium: 2, risk.High: 3}

// Dates and slips never improve. A level may drop only when another task becomes the
// bottleneck and this one leaves the critical path; the delayed task's never drops.
func TestLongerDelayNeverReducesImpact(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		plan := drawPlan(t)
		target := rapid.IntRange(0, len(plan.Tasks)-1).Draw(t, "delayed task")
		plan.Tasks[target].CompletedAt = nil
		less := rapid.IntRange(0, 30).Draw(t, "delay")
		more := less + rapid.IntRange(0, 30).Draw(t, "extra delay")
		id := plan.Tasks[target].ID
		short := analyze(t, plan, &risk.Change{TaskID: id, DelayDays: &less})
		long := analyze(t, plan, &risk.Change{TaskID: id, DelayDays: &more})
		if long.ForecastFinish.Before(short.ForecastFinish) || long.ProjectSlipMinutes < short.ProjectSlipMinutes || long.LaunchSlipMinutes < short.LaunchSlipMinutes {
			t.Fatalf("project improved: %+v then %+v", short, long)
		}
		for i := range short.Tasks {
			a, b := short.Tasks[i], long.Tasks[i]
			if b.EarliestFinish.Before(a.EarliestFinish) || b.EarliestStart.Before(a.EarliestStart) || b.SlipMinutes < a.SlipMinutes || b.MilestoneSlipMinutes < a.MilestoneSlipMinutes || (rank[b.Risk] < rank[a.Risk] && (a.TaskID == id || !a.Critical || b.Critical)) {
				t.Fatalf("task improved: %+v then %+v", a, b)
			}
		}
	})
}

func TestInputOrderDoesNotChangeTheResult(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		plan := drawPlan(t)
		shuffled := plan
		shuffled.Tasks = rapid.Permutation(plan.Tasks).Draw(t, "task order")
		shuffled.Dependencies = rapid.Permutation(plan.Dependencies).Draw(t, "dependency order")
		if a, b := analyze(t, plan, nil), analyze(t, shuffled, nil); !reflect.DeepEqual(a, b) {
			t.Fatalf("order changed the result\n%+v\n%+v", a, b)
		}
	})
}

// No open task may start before every blocker has finished.
func TestForecastRespectsDependencies(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		plan := drawPlan(t)
		byID := map[string]risk.Impact{}
		for _, impact := range analyze(t, plan, nil).Tasks {
			byID[impact.TaskID] = impact
		}
		done := map[string]bool{}
		for _, task := range plan.Tasks {
			done[task.ID] = task.CompletedAt != nil
		}
		for _, edge := range plan.Dependencies {
			if !done[edge.TaskID] && byID[edge.TaskID].EarliestStart.Before(byID[edge.BlockerID].EarliestFinish) {
				t.Fatalf("%s starts before %s finishes", edge.TaskID, edge.BlockerID)
			}
		}
	})
}

// The check made before saving a dependency and the engine always agree, and a
// dependency that closes a loop is always refused.
func TestCyclesAreAlwaysRefused(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		plan := drawPlan(t)
		graph, e := risk.Compile(plan)
		if e != nil {
			t.Fatal(e)
		}
		last := len(plan.Tasks) - 1
		from, to := rapid.IntRange(0, last).Draw(t, "task"), rapid.IntRange(0, last).Draw(t, "blocker")
		added := risk.Dependency{TaskID: plan.Tasks[from].ID, BlockerID: plan.Tasks[to].ID}
		predicted, e := graph.WouldCreateCycle(added.TaskID, added.BlockerID)
		if e != nil {
			t.Fatal(e)
		}
		if from > to && predicted {
			t.Fatal("harmless dependency refused")
		}
		_, e = risk.Compile(risk.Plan{Start: plan.Start, Tasks: plan.Tasks, Dependencies: append(append([]risk.Dependency{}, plan.Dependencies...), added)})
		if errors.Is(e, risk.ErrCycle) != predicted || (e != nil && !predicted) {
			t.Fatalf("predicted cycle %v, engine says %v", predicted, e)
		}
		if len(plan.Dependencies) > 0 {
			edge := rapid.SampledFrom(plan.Dependencies).Draw(t, "reversed")
			loop, e := graph.WouldCreateCycle(edge.BlockerID, edge.TaskID)
			if e != nil || !loop {
				t.Fatalf("loop accepted: %v", e)
			}
		}
	})
}
