package scheduler

import (
	"testing"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/apierrors"
)

func TestInternalScheduleIsValidKeys(t *testing.T) {
	cases := []struct {
		name     string
		schedule InternalSchedule
		key      string
		params   apierrors.Params
	}{
		{"invalid cron", InternalSchedule{Name: "s", CronExpr: "every day", JobType: "fact"},
			apierrors.KeyScheduleInvalidCron, apierrors.Params{"expression": "every day"}},
		{"invalid job type", InternalSchedule{Name: "s", CronExpr: "0 */15 * * *", JobType: "unknown"},
			apierrors.KeyScheduleInvalidJobType, apierrors.Params{"jobType": "unknown"}},
		{"missing job", InternalSchedule{Name: "s", CronExpr: "0 */15 * * *", JobType: "fact"},
			apierrors.KeyValidationMissingField, apierrors.Params{"field": "Job"}},
		{"invalid job", InternalSchedule{Name: "s", CronExpr: "0 */15 * * *", JobType: "fact", Job: &FactCalculationJob{}},
			apierrors.KeyValidationMissingField, apierrors.Params{"field": "FactIds"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := c.schedule.IsValid()
			keyed, ok := apierrors.From(err)
			if !ok {
				t.Fatalf("IsValid() error %v has no key", err)
			}
			if keyed.Key != c.key || len(keyed.Params) != len(c.params) {
				t.Fatalf("IsValid() key = %q, params %v; want %q, params %v", keyed.Key, keyed.Params, c.key, c.params)
			}
			for name, value := range c.params {
				if keyed.Params[name] != value {
					t.Errorf("IsValid() param %s = %v, want %v", name, keyed.Params[name], value)
				}
			}
		})
	}
}
