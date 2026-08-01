package utils

type ErrorResponse struct {
	Status  string             `json:"status"`
	Code    string             `json:"code"`
	Message string             `json:"message"`
	Data    *map[string]string `json:"data,omitempty"`
}

var (
	ERR_UNAUTHORIZED_USER   = "unauthorized_user"
	ERR_SERVER_ERROR        = "server_error"
	ERR_INVALID_REQUEST     = "invalid_request"
	ERR_INVALID_ENTRY       = "invalid_entry"
	ERR_INCORRECT_OTP       = "incorrect_otp"
	ERR_INVALID_TOKEN       = "invalid_token"
	ERR_INVALID_CREDENTIALS = "invalid_credentials"
	ERR_UNVERIFIED_USER     = "unverified_user"
	ERR_NON_EXISTENT        = "non_existent"
	ERR_INVALID_PAGE        = "invalid_page"
	ERR_INVALID_VALUE       = "invalid_value"
	ERR_NOT_ALLOWED         = "not_allowed"
	ERR_FEATURE_DISABLED    = "feature_disabled"
	ERR_INVALID_DATA_TYPE   = "invalid_data_type"
)

func (obj ErrorResponse) Init() ErrorResponse {
	if obj.Status == "" {
		obj.Status = "failure"
	}
	return obj
}

func RequestErr(code string, message string, opts ...map[string]string) ErrorResponse {
	var data *map[string]string
	// check if data is provided as an argument
	if len(opts) > 0 {
		data = &opts[0]
	}
	resp := ErrorResponse{Code: code, Message: message, Data: data}.Init()
	return resp
}
