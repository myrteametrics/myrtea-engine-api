package apierrors

// Keys of the business errors returned by the API in the "key" field, along with their "params".
// A key is published to the clients which translate it: never rename or remove one, add a new key instead.
const (
	// KeyRequestInvalidJSON : the body of the request is not valid JSON (or does not match the expected types)
	KeyRequestInvalidJSON = "request.invalid_json"
	// KeySecurityForbidden : the user does not have the permission required by the request
	KeySecurityForbidden = "security.forbidden"

	// KeyValidationMissingField : a mandatory field is missing. Params: field
	KeyValidationMissingField = "validation.missing_field"
	// KeyValidationTooLong : a field exceeds its maximum number of characters. Params: field, max
	KeyValidationTooLong = "validation.too_long"
	// KeyValidationTooShort : a field is shorter than its minimum number of characters. Params: field, min
	KeyValidationTooShort = "validation.too_short"
	// KeyValidationValueTooLong : a value exceeds the size of its database column (the field is unknown). Params: max
	KeyValidationValueTooLong = "validation.value_too_long"
	// KeyValidationValueTooLongNoLimit : a value exceeds the size of its database column (the field and the limit are unknown)
	KeyValidationValueTooLongNoLimit = "validation.value_too_long_no_limit"
	// KeyValidationInvalidColor : a color is not in the #RRGGBB format. Params: field
	KeyValidationInvalidColor = "validation.invalid_color"
	// KeyValidationExpressionNotEvaluable : a parameter value is not a valid expression. Params: key
	KeyValidationExpressionNotEvaluable = "validation.expression_not_evaluable"

	// KeyResourceDuplicateName : a resource with the same name already exists. Params: resource, name
	KeyResourceDuplicateName = "resource.duplicate_name"
	// KeyResourceDuplicateValue : a resource with the same value of a unique field already exists. Params: resource, field, value
	KeyResourceDuplicateValue = "resource.duplicate_value"
	// KeyResourceDuplicate : a resource with the same value of a unique field already exists (the value is unknown). Params: resource, field
	KeyResourceDuplicate = "resource.duplicate"
	// KeyResourceDuplicateUnknown : a resource with the same unique values already exists (the resource is unknown)
	KeyResourceDuplicateUnknown = "resource.duplicate_unknown"

	// KeyRoleInUseByUser : a role cannot be deleted while it is assigned to users
	KeyRoleInUseByUser = "role.in_use_by_user"
	// KeyRoleInUseByAPIKey : a role cannot be deleted while API keys use it
	KeyRoleInUseByAPIKey = "role.in_use_by_api_key"
	// KeyRoleInUse : a role cannot be deleted while other resources use it
	KeyRoleInUse = "role.in_use"
	// KeyRoleNotFound : a role given to a user does not exist. Params: id
	KeyRoleNotFound = "role.not_found"
	// KeyPermissionInUseByRole : a permission cannot be deleted while it is attached to roles
	KeyPermissionInUseByRole = "permission.in_use_by_role"
	// KeyUserCannotDeleteSelf : a user cannot delete its own user
	KeyUserCannotDeleteSelf = "user.cannot_delete_self"
	// KeyAPIKeyExpirationInPast : the expiration date of an API key is not in the future
	KeyAPIKeyExpirationInPast = "api_key.expiration_in_past"

	// KeyModelInUseByFacts : a model cannot be deleted while facts use it. Params: count, facts
	KeyModelInUseByFacts = "model.in_use_by_facts"
	// KeyModelNameNotLowercase : the name of a model must be lower case
	KeyModelNameNotLowercase = "model.name_not_lowercase"
	// KeyRuleInvalidBodyTemplate : the body template of a rule case cannot be parsed. Params: case
	KeyRuleInvalidBodyTemplate = "rule.invalid_body_template"
	// KeyScheduleInvalidCron : the cron expression of a scheduled task is invalid. Params: expression
	KeyScheduleInvalidCron = "schedule.invalid_cron"
	// KeyScheduleInvalidJobType : the job type of a scheduled task is unknown. Params: jobType
	KeyScheduleInvalidJobType = "schedule.invalid_job_type"
	// KeyCalendarInUnion : a calendar cannot be deleted while it is part of, or contains, a union of calendars
	KeyCalendarInUnion = "calendar.in_union"
	// KeyCalendarUsedBySituation : a calendar cannot be deleted while situations use it
	KeyCalendarUsedBySituation = "calendar.used_by_situation"
	// KeyCalendarUsedByTemplateInstance : a calendar cannot be deleted while situation template instances use it
	KeyCalendarUsedByTemplateInstance = "calendar.used_by_template_instance"
	// KeyCalendarUsedByRule : a calendar cannot be deleted while rules use it
	KeyCalendarUsedByRule = "calendar.used_by_rule"
	// KeyCalendarInUse : a calendar cannot be deleted while other resources use it
	KeyCalendarInUse = "calendar.in_use"
	// KeyTagInvalidName : the name of a tag exceeds its maximum number of characters. Params: max
	KeyTagInvalidName = "tag.invalid_name"
	// KeyElasticConfigDefaultExists : another Elasticsearch configuration is already the default one
	KeyElasticConfigDefaultExists = "elastic_config.default_exists"
	// KeyFolderMaxDepth : a folder cannot be created deeper than the maximum depth. Params: max
	KeyFolderMaxDepth = "folder.max_depth"
)

// Resources named in the "resource" parameter of the duplicate keys
const (
	ResourceModel               = "model"
	ResourceFact                = "fact"
	ResourceSituation           = "situation"
	ResourceRule                = "rule"
	ResourceRole                = "role"
	ResourceUser                = "user"
	ResourceUserGroup           = "user_group"
	ResourceMailTemplate        = "mail_template"
	ResourceConnectorConfig     = "connector_config"
	ResourceTag                 = "tag"
	ResourceVariable            = "variable"
	ResourceTemplateInstance    = "template_instance"
	ResourceFunctionalSituation = "functional_situation"
	ResourceFolder              = "folder"
	ResourceAction              = "action"
	ResourceRootCause           = "root_cause"
)
