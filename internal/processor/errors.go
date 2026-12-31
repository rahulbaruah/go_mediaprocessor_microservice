package processor

type Code string

const (
	InvalidRequest Code = "INVALID_REQUEST"
	InvalidMedia   Code = "INVALID_MEDIA"
	Unsupported    Code = "UNSUPPORTED_FORMAT"
	BudgetExceeded Code = "PROCESSING_BUDGET_EXCEEDED"
	PosterFailed   Code = "POSTER_FAILED"
	EncodeFailed   Code = "ENCODE_FAILED"
	InputNotFound  Code = "INPUT_NOT_FOUND"
	OutputConflict Code = "OUTPUT_CONFLICT"
	StorageDenied  Code = "STORAGE_ACCESS_DENIED"
	StorageFailed  Code = "STORAGE_FAILED"
	StorageBusy    Code = "STORAGE_UNAVAILABLE"
	InternalError  Code = "INTERNAL_ERROR"
)

type Failure struct {
	Code      Code   `json:"code"`
	Stage     string `json:"stage"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func (f *Failure) Error() string { return f.Message }

func Fail(code Code, stage, message string) *Failure {
	return &Failure{Code: code, Stage: stage, Message: message, Retryable: code == StorageBusy}
}
