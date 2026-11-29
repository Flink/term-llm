package serve

import (
	"context"
	"database/sql"
	servejobs "github.com/term-llm/term-llm/internal/app/serve/jobs"
	"github.com/term-llm/term-llm/internal/jobs"
)

const exitReasonNatural = jobs.ExitReasonNatural

const exitReasonMaxTurns = jobs.ExitReasonMaxTurns

const exitReasonTimeout = jobs.ExitReasonTimeout

const exitReasonCancelled = jobs.ExitReasonCancelled

const exitReasonException = jobs.ExitReasonException

const exitReasonEmpty = jobs.ExitReasonEmpty

const exitReasonWorkerLost = jobs.ExitReasonWorkerLost

type jobsV2RunnerType = servejobs.RunnerType
type jobsV2TriggerType = servejobs.TriggerType
type jobsV2RunStatus = servejobs.RunStatus
type jobsV2RetryPolicy = servejobs.RetryPolicy
type jobsV2TriggerConfig = servejobs.TriggerConfig
type jobsV2JobRequest = servejobs.JobRequest
type jobsV2Job = servejobs.Job
type jobsV2RunEvent = servejobs.RunEvent
type jobsV2RunResult = servejobs.RunResult
type jobsV2RunDoneNotifier = servejobs.RunDoneNotifier
type jobsV2Runner = servejobs.Runner
type jobsV2Run = servejobs.Run
type jobsV2Manager = servejobs.Manager

const jobsV2RunnerLLM = servejobs.RunnerLLM
const jobsV2RunnerProgram = servejobs.RunnerProgram
const jobsV2TriggerManual = servejobs.TriggerManual
const jobsV2TriggerOnce = servejobs.TriggerOnce
const jobsV2TriggerCron = servejobs.TriggerCron
const jobsV2RunQueued = servejobs.RunQueued
const jobsV2RunClaimed = servejobs.RunClaimed
const jobsV2RunRunning = servejobs.RunRunning
const jobsV2RunSucceeded = servejobs.RunSucceeded
const jobsV2RunFailed = servejobs.RunFailed
const jobsV2RunCancelled = servejobs.RunCancelled
const jobsV2RunCancelRequested = servejobs.RunCancelRequested
const jobsV2RunTimedOut = servejobs.RunTimedOut
const jobsV2RunSkipped = servejobs.RunSkipped
const jobsV2MisfireSkip = servejobs.MisfireSkip
const jobsV2MisfireRun = servejobs.MisfireRun

type progressWriter = servejobs.ProgressWriter

var jobsV2JobToRequest = servejobs.JobToRequest

// initJobsV2Schema is retained for callers outside the scheduler (doctor).
func initJobsV2Schema(ctx context.Context, db *sql.DB) error {
	return servejobs.InitSchema(ctx, db)
}
