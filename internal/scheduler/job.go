package scheduler

import (
	"encoding/json"
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/apierrors"
	"github.com/robfig/cron/v3"
	"go.uber.org/zap"
)

// InternalJob embed the external "standard" cron job with some additionnal data
type InternalJob interface {
	cron.Job
	IsValid() (bool, error)
}

var jobTypes = map[string]struct{}{
	"fact":              {},
	"baseline":          {},
	"compact":           {},
	"purge":             {},
	"elastic_doc_purge": {},
}

// InternalSchedule wrap a schedule
type InternalSchedule struct {
	ID       int64       `json:"id"`
	Name     string      `json:"name"`
	CronExpr string      `json:"cronexpr" example:"0 */15 * * *"`
	JobType  string      `json:"jobtype" enums:"fact,baseline,compact,purge,elastic_doc_purge"`
	Job      InternalJob `json:"job"`
	Enabled  bool        `json:"enabled"`
}

// NameMaxLength is the maximum number of characters of a schedule name (varchar(100) in database)
const NameMaxLength = 100

// IsValid checks if an internal schedule definition is valid and has no missing mandatory fields
func (schedule *InternalSchedule) IsValid() (bool, error) {
	if schedule.Name == "" {
		return false, apierrors.Missing("Name")
	}
	if utf8.RuneCountInString(schedule.Name) > NameMaxLength {
		return false, apierrors.TooLong("name", NameMaxLength)
	}
	if schedule.CronExpr == "" {
		return false, apierrors.Missing("CronExpr")
	}
	if _, err := cronParser.Parse(schedule.CronExpr); err != nil {
		return false, apierrors.Errorf(apierrors.KeyScheduleInvalidCron, apierrors.Params{"expression": schedule.CronExpr}, "invalid CronExpr%w", err)
	}
	if schedule.JobType == "" {
		return false, apierrors.Missing("JobType")
	}
	if _, ok := jobTypes[schedule.JobType]; !ok {
		return false, apierrors.New(apierrors.KeyScheduleInvalidJobType, apierrors.Params{"jobType": schedule.JobType}, "invalid JobType")
	}
	if schedule.Job == nil {
		return false, apierrors.Missing("Job")
	}
	if ok, err := schedule.Job.IsValid(); !ok {
		return false, fmt.Errorf("job is invalid:%w", err)
	}
	return true, nil
}

// UnmarshalJSON unmarshals a json object as a InternalSchedule
func (schedule *InternalSchedule) UnmarshalJSON(data []byte) error {
	type Alias InternalSchedule
	aux := &struct {
		Job *json.RawMessage `json:"job"`
		*Alias
	}{
		Alias: (*Alias)(schedule),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	job, err := UnmarshalInternalJob(aux.JobType, *aux.Job, aux.ID)
	if err != nil {
		return err
	}
	schedule.Job = job
	return nil
}

// UnmarshalInternalJob unmarshal a fact from a json string
func UnmarshalInternalJob(t string, b json.RawMessage, scheduleID int64) (InternalJob, error) {
	var job InternalJob
	var err error
	switch t {
	case "fact":
		var tJob FactCalculationJob
		err = json.Unmarshal(b, &tJob)
		if !boostConfigured(tJob.JobBoostInfo) {
			tJob.JobBoostInfo = nil
		}
		tJob.ScheduleID = scheduleID
		if tJob.JobBoostInfo != nil && tJob.JobBoostInfo.JobID == "" {
			tJob.JobBoostInfo.JobID = strconv.FormatInt(scheduleID, 10)
		}
		job = tJob

	case "compact":
		var tJob CompactHistoryJob
		err = json.Unmarshal(b, &tJob)
		tJob.ScheduleID = scheduleID
		job = tJob
	case "purge":
		var tJob PurgeHistoryJob
		err = json.Unmarshal(b, &tJob)
		tJob.ScheduleID = scheduleID
		job = tJob
	case "elastic_doc_purge":
		var tJob ElasticDocPurgeJob
		err = json.Unmarshal(b, &tJob)
		tJob.ScheduleID = scheduleID
		job = tJob

	default:
		zap.L().Error("unknown internal job type", zap.String("type", t))
	}
	return job, err
}
