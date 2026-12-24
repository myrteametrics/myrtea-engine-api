package tasker

import (
	"bytes"
	stdcontext "context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/utils/emailutils"
	email2 "github.com/myrteametrics/myrtea-engine-api/v5/pkg/email"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/fact"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/explainer"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/export"
	"go.uber.org/zap"
)

// Temp solution before proper task condition trigger
var cache = make(map[string]time.Time)

func verifyCache(key string, timeout time.Duration) bool {
	if val, ok := cache[key]; ok && time.Now().UTC().Before(val) {
		return false
	}
	cache[key] = time.Now().UTC().Add(timeout)
	return true
}

// SituationReportingTask struct for close issues created in the current day from the BRMS
type SituationReportingTask struct {
	ID                  string          `json:"id"`
	IssueID             string          `json:"issueId"`
	Subject             string          `json:"subject"`
	BodyTemplate        string          `json:"bodyTemplate"`
	To                  []string        `json:"to"`
	Cc                  []string        `json:"cc,omitempty"`
	AttachmentFileNames []string        `json:"attachmentFileNames"`
	AttachmentFactIDs   []int64         `json:"attachmentFactIds"`
	Columns             []export.Column `json:"columns"`
	Separator           rune            `json:"separator"`
	Timeout             string          `json:"timeout"`
}

func buildSituationReportingTask(parameters map[string]interface{}) (SituationReportingTask, error) {
	task := SituationReportingTask{}

	if val, ok := parameters["id"].(string); ok && val != "" {
		task.ID = val
	} else {
		return task, errors.New("missing or invalid 'id' parameter (string not empty required)")
	}

	if val, ok := parameters["issueId"].(string); ok && val != "" {
		task.IssueID = val
	}

	if val, ok := parameters["subject"].(string); ok && val != "" {
		task.Subject = val
	} else {
		return task, errors.New("missing or invalid 'subject' parameter (string not empty required)")
	}

	if val, ok := parameters["bodyTemplate"].(string); ok && val != "" {
		task.BodyTemplate = strings.ReplaceAll(val, "'", "\"")
	} else {
		return task, errors.New("missing or invalid 'bodyTemplate' parameter (string not empty required)")
	}

	if val, ok := parameters["to"].(string); ok && val != "" {
		task.To = strings.Split(val, ",")
	} else {
		return task, errors.New("missing or invalid 'to' parameter (string not empty required)")
	}

	if val, ok := parameters["cc"].(string); ok && val != "" {
		task.Cc = strings.Split(val, ",")
	} else if val == "" {
		task.Cc = []string{}
	} else {
		return task, errors.New("Invalid 'cc' parameter")
	}

	if val, ok := parameters["attachmentFileNames"].(string); ok && val != "" {
		task.AttachmentFileNames = strings.Split(val, ",")
	}

	if val, ok := parameters["attachmentFactIds"].(string); ok && val != "" {
		factIDs := strings.Split(val, ",")
		for _, factIDStr := range factIDs {
			if factID, err := strconv.ParseInt(factIDStr, 10, 64); err == nil {
				task.AttachmentFactIDs = append(task.AttachmentFactIDs, factID)
			} else {
				return task, errors.New("missing or invalid 'attachmentFactIDs' parameter (string is not an integer)")
			}
		}
	}
	if len(task.AttachmentFileNames) > 1 {
		return task, errors.New("parameter 'attachmentFileName' must only contains one value (for now)")
	}
	if len(task.AttachmentFactIDs) > 1 {
		return task, errors.New("parameter 'attachmentFactID' must only contains one value (for now)")
	}
	if len(task.AttachmentFileNames) != len(task.AttachmentFactIDs) {
		return task, errors.New("parameters 'attachmentFileName' and 'attachmentFactID' have different length")
	}

	if val, ok := parameters["columns"].(string); ok && val != "" {
		columns := strings.Split(val, ",")
		var columnsLabel []string

		if val, ok = parameters["columnsLabel"].(string); ok && val != "" {
			columnsLabel = strings.Split(val, ",")
		}

		if len(columns) != len(columnsLabel) {
			return task, errors.New("parameters 'columns' and 'columns label' have different length")
		}

		formatColumnsDataMap := make(map[string]string)

		if val, ok = parameters["formateColumns"].(string); ok && val != "" {
			formatColumnsData := strings.Split(val, ",")
			for _, formatData := range formatColumnsData {
				parts := strings.Split(formatData, ";")
				if len(parts) != 2 {
					continue
				}
				key := strings.TrimSpace(parts[0])
				formatColumnsDataMap[key] = parts[1]
			}
		}

		for i, column := range columns {
			exportColumn := export.Column{
				Name:  column,
				Label: columnsLabel[i],
			}

			if format, ok := formatColumnsDataMap[column]; ok {
				exportColumn.Format = format
			}

			task.Columns = append(task.Columns, exportColumn)
		}
	}

	if val, ok := parameters["separator"].(string); ok && val != "" {
		task.Separator = []rune(val)[0]
	} else {
		task.Separator = ','
	}

	if val, ok := parameters["timeout"].(string); ok && val != "" {
		task.Timeout = val
	} else {
		return task, errors.New("missing or not valid 'timeout' parameter (string not empty required)")
	}

	return task, nil
}

func (task SituationReportingTask) String() string {
	return fmt.Sprint("situation reporting with id: ", task.ID)
}

// GetID returns the task key
func (task SituationReportingTask) GetID() string {
	return task.ID
}

// Perform executes the task
func (task SituationReportingTask) Perform(key string, context ContextData) error {
	zap.L().Info("Perform SituationReportingTask", zap.Any("task", task), zap.Any("key", key), zap.Any("context", context))

	//	Parsing the timeout from string to duration
	timeoutDuration, err := time.ParseDuration(task.Timeout)
	if err != nil {
		return err
	}

	if !verifyCache(key, timeoutDuration) {
		zap.L().Debug("SituationReportingTask skipped - timeout not reached")
		return nil
	}

	if task.IssueID != "" {
		isOpen, _, err := explainer.IsOpenOrDraftIssue(task.IssueID)
		if err != nil {
			zap.L().Error("Cannot search in issue history", zap.String("key", key), zap.Error(err))
			return err
		}
		if isOpen {
			zap.L().Debug("SituationReportingTask creation skipped - open/draft issue already existed")
			return nil
		}
	}

	situationData := context.HistorySituationFlattenData
	zap.L().Debug("GetSituationKnowledge()", zap.Any("situationData", situationData))

	var body []byte
	body, err = emailutils.BuildMessageBody(task.BodyTemplate, situationData)
	if err != nil {
		zap.L().Error("Error Building MessageBody", zap.Error(err))
		body = []byte("<p>Error Building MessageBody</p>")
	}
	zap.L().Debug("BuildMessageBody()", zap.Any("situationData", situationData))

	// The attachments are sent inside the email, so they are necessarily held in memory: their total size
	// is capped to avoid exhausting the engine memory with facts returning too many documents
	maxSizeMB := viper.GetInt64("SITUATION_REPORTING_ATTACHMENTS_MAX_SIZE_MB")
	var attachmentsSize int64

	attachments := make([]email2.MessageAttachment, 0)
	for i, attachmentFactID := range task.AttachmentFactIDs {
		f, found, err := fact.R().Get(attachmentFactID)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("attachment fact with id %d not found", attachmentFactID)
		}

		csvAttachment := new(bytes.Buffer)
		var rowCount int64
		limit, ok := attachmentSizeLimit(maxSizeMB*1024*1024, attachmentsSize)
		if ok {
			rowCount, err = export.ExportFactHitsToCSV(stdcontext.Background(), f, csvAttachment,
				export.CSVParameters{Columns: task.Columns, Separator: string(task.Separator)}, limit)
		} else {
			err = export.ErrSizeLimitExceeded
		}
		if errors.Is(err, export.ErrSizeLimitExceeded) {
			zap.L().Error("SituationReportingTask attachments are too large, email not sent",
				zap.String("key", key), zap.Int64("factID", attachmentFactID), zap.Int64("maxSizeMB", maxSizeMB))
			return fmt.Errorf("attachments exceed %d MB in total at fact %d: %w", maxSizeMB, attachmentFactID, err)
		}
		if err != nil {
			return err
		}

		var attachmentFileName = task.AttachmentFileNames[i]
		attachments = append(attachments, email2.MessageAttachment{
			FileName: attachmentFileName,
			Mime:     "application/octet-stream",
			Content:  csvAttachment.Bytes(),
		})

		attachmentsSize += int64(csvAttachment.Len())

		zap.L().Debug("Attachments Added", zap.Int64("factID", attachmentFactID), zap.Int64("rows", rowCount))
	}

	message := email2.NewMessage(task.Subject, "text/html", string(body))
	message.To = task.To
	message.CC = task.Cc
	message.Attachments = attachments
	zap.L().Debug("Message ready to be sent")

	zap.L().Debug("Email sender ready")

	err = email2.S().Send(message)
	if err != nil {
		return err
	}
	zap.L().Info("Email sent !")

	return nil
}

// attachmentSizeLimit returns the size limit of the next attachment of an email, from the limit of all the
// attachments of the email (maxTotal, 0 or less for no limit) and the size of the attachments already built.
// ok is false when these attachments already reach maxTotal. A limit of 0 means no limit.
func attachmentSizeLimit(maxTotal, used int64) (limit int64, ok bool) {
	if maxTotal <= 0 {
		return 0, true
	}
	if used >= maxTotal {
		return 0, false
	}
	return maxTotal - used, true
}
