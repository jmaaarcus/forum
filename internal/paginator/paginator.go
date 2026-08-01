package paginator

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/schemas"
	"github.com/jmaaarcus/forum/pkg/utils"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const DefaultPageSize = 50
const MaxPageSize = 200

type Options struct {
	DefaultPageSize int
	MaxPageSize     int
}

type Params struct {
	Page    int
	PerPage int
}

func normalizeOptions(opts ...Options) Options {
	result := Options{DefaultPageSize: DefaultPageSize, MaxPageSize: MaxPageSize}
	if len(opts) == 0 {
		return result
	}
	if opts[0].DefaultPageSize > 0 {
		result.DefaultPageSize = opts[0].DefaultPageSize
	}
	if opts[0].MaxPageSize > 0 {
		result.MaxPageSize = opts[0].MaxPageSize
	}
	if result.DefaultPageSize > result.MaxPageSize {
		result.DefaultPageSize = result.MaxPageSize
	}
	return result
}

func parsePositiveInt(raw string, field string) (int, *utils.ErrorResponse) {
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		errData := utils.RequestErr(utils.ERR_INVALID_PAGE, fmt.Sprintf("%s must be a positive integer", field))
		return 0, &errData
	}
	return value, nil
}

// ParseParams accepts page-number pagination through page and either per_page
// or page_size. Supplying both page-size aliases with different values is
// rejected to keep requests deterministic.
func ParseParams(c *fiber.Ctx, opts ...Options) (Params, *utils.ErrorResponse) {
	settings := normalizeOptions(opts...)
	params := Params{Page: 1, PerPage: settings.DefaultPageSize}

	if rawPage := strings.TrimSpace(c.Query("page")); rawPage != "" {
		page, errData := parsePositiveInt(rawPage, "page")
		if errData != nil {
			return Params{}, errData
		}
		params.Page = page
	}

	perPageRaw := strings.TrimSpace(c.Query("per_page"))
	pageSizeRaw := strings.TrimSpace(c.Query("page_size"))
	var requestedSize int
	if perPageRaw != "" {
		value, errData := parsePositiveInt(perPageRaw, "per_page")
		if errData != nil {
			return Params{}, errData
		}
		requestedSize = value
	}
	if pageSizeRaw != "" {
		value, errData := parsePositiveInt(pageSizeRaw, "page_size")
		if errData != nil {
			return Params{}, errData
		}
		if requestedSize != 0 && requestedSize != value {
			errData := utils.RequestErr(utils.ERR_INVALID_PAGE, "per_page and page_size must match when both are supplied")
			return Params{}, &errData
		}
		requestedSize = value
	}
	if requestedSize != 0 {
		if requestedSize > settings.MaxPageSize {
			errData := utils.RequestErr(utils.ERR_INVALID_PAGE, fmt.Sprintf("page size must not exceed %d", settings.MaxPageSize))
			return Params{}, &errData
		}
		params.PerPage = requestedSize
	}
	return params, nil
}

func pageOffset(params Params) (int64, *utils.ErrorResponse) {
	page := int64(params.Page)
	perPage := int64(params.PerPage)
	const maxInt64 = int64(^uint64(0) >> 1)
	if page < 1 || perPage < 1 || page-1 > maxInt64/perPage {
		errData := utils.RequestErr(utils.ERR_INVALID_PAGE, "Pagination offset is too large")
		return 0, &errData
	}
	return (page - 1) * perPage, nil
}

func metadata(totalItems int64, params Params) (*schemas.PaginatedResponseDataSchema, *utils.ErrorResponse) {
	pageSize := int64(params.PerPage)
	lastPage64 := totalItems / pageSize
	if totalItems%pageSize != 0 {
		lastPage64++
	}
	if lastPage64 == 0 {
		lastPage64 = 1
	}
	maxInt := int64(^uint(0) >> 1)
	if lastPage64 > maxInt {
		errData := utils.RequestErr(utils.ERR_SERVER_ERROR, "Pagination range exceeds platform limits")
		return nil, &errData
	}
	lastPage := int(lastPage64)
	if params.Page > lastPage {
		errData := utils.RequestErr(utils.ERR_INVALID_PAGE, "Page number is out of range")
		return nil, &errData
	}

	from := 0
	to := 0
	if totalItems > 0 {
		from = ((params.Page - 1) * params.PerPage) + 1
		to = params.Page * params.PerPage
		if int64(to) > totalItems {
			to = int(totalItems)
		}
	}

	var nextPage *uint
	if params.Page < lastPage {
		value := uint(params.Page + 1)
		nextPage = &value
	}
	var previousPage *uint
	if params.Page > 1 {
		value := uint(params.Page - 1)
		previousPage = &value
	}

	return &schemas.PaginatedResponseDataSchema{
		PerPage:      uint(params.PerPage),
		CurrentPage:  uint(params.Page),
		LastPage:     uint(lastPage),
		TotalItems:   uint(totalItems),
		From:         uint(from),
		To:           uint(to),
		NextPage:     nextPage,
		PreviousPage: previousPage,
		HasNext:      params.Page < lastPage,
		HasPrevious:  params.Page > 1,
	}, nil
}

func pageURL(c *fiber.Ctx, page int, perPage int) string {
	queryValues := make(url.Values)
	c.Context().QueryArgs().VisitAll(func(key, value []byte) {
		name := string(key)
		if name == "page" || name == "per_page" || name == "page_size" {
			return
		}
		queryValues.Add(name, string(value))
	})
	queryValues.Set("page", strconv.Itoa(page))
	queryValues.Set("per_page", strconv.Itoa(perPage))
	path := c.OriginalURL()
	if index := strings.IndexByte(path, '?'); index >= 0 {
		path = path[:index]
	}
	return path + "?" + queryValues.Encode()
}

func ErrorStatus(errData *utils.ErrorResponse) int {
	if errData != nil && errData.Code == utils.ERR_SERVER_ERROR {
		return fiber.StatusInternalServerError
	}
	return fiber.StatusBadRequest
}

func SetHeaders(c *fiber.Ctx, data *schemas.PaginatedResponseDataSchema) {
	c.Set("X-Page", strconv.FormatUint(uint64(data.CurrentPage), 10))
	c.Set("X-Per-Page", strconv.FormatUint(uint64(data.PerPage), 10))
	c.Set("X-Total-Count", strconv.FormatUint(uint64(data.TotalItems), 10))
	c.Set("X-Total-Pages", strconv.FormatUint(uint64(data.LastPage), 10))

	links := make([]string, 0, 4)
	links = append(links, fmt.Sprintf("<%s>; rel=\"first\"", pageURL(c, 1, int(data.PerPage))))
	links = append(links, fmt.Sprintf("<%s>; rel=\"last\"", pageURL(c, int(data.LastPage), int(data.PerPage))))
	if data.PreviousPage != nil {
		links = append(links, fmt.Sprintf("<%s>; rel=\"prev\"", pageURL(c, int(*data.PreviousPage), int(data.PerPage))))
	}
	if data.NextPage != nil {
		links = append(links, fmt.Sprintf("<%s>; rel=\"next\"", pageURL(c, int(*data.NextPage), int(data.PerPage))))
	}
	c.Set("Link", strings.Join(links, ", "))
}

type MongoQuery struct {
	Collection *mongo.Collection
	Filter     any
	Options    *options.FindOptionsBuilder
	After      func(context.Context, any) error
}

// PaginateDB performs CountDocuments plus skip/limit directly in MongoDB. The
// destination must be a non-nil pointer to a slice.
func PaginateDB(query *MongoQuery, c *fiber.Ctx, destination any, opts ...Options) (*schemas.PaginatedResponseDataSchema, *utils.ErrorResponse) {
	params, errData := ParseParams(c, opts...)
	if errData != nil {
		return nil, errData
	}
	offset, errData := pageOffset(params)
	if errData != nil {
		return nil, errData
	}
	value := reflect.ValueOf(destination)
	if value.Kind() != reflect.Ptr || value.IsNil() || value.Elem().Kind() != reflect.Slice {
		errData := utils.RequestErr(utils.ERR_INVALID_DATA_TYPE, "Paginator destination must be a non-nil pointer to a slice")
		return nil, &errData
	}
	if query == nil || query.Collection == nil {
		errData := utils.RequestErr(utils.ERR_SERVER_ERROR, "Paginator query is not configured")
		return nil, &errData
	}
	filter := query.Filter
	if filter == nil {
		filter = map[string]any{}
	}
	baseContext := c.UserContext()
	if baseContext == nil {
		baseContext = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseContext, 15*time.Second)
	defer cancel()

	type countResult struct {
		total int64
		err   error
	}
	countDone := make(chan countResult, 1)
	go func() {
		total, err := query.Collection.CountDocuments(ctx, filter)
		countDone <- countResult{total: total, err: err}
	}()

	findOpts := query.Options
	if findOpts == nil {
		findOpts = options.Find()
	}
	findOpts.SetSkip(offset).SetLimit(int64(params.PerPage))
	cursor, findErr := query.Collection.Find(ctx, filter, findOpts)
	if findErr == nil {
		defer cursor.Close(ctx)
		findErr = cursor.All(ctx, destination)
	}

	count := <-countDone
	if count.err != nil {
		errData := utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to count paginated records")
		return nil, &errData
	}
	if findErr != nil {
		errData := utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to fetch paginated records")
		return nil, &errData
	}
	data, errData := metadata(count.total, params)
	if errData != nil {
		return nil, errData
	}
	if query.After != nil {
		if err := query.After(ctx, destination); err != nil {
			errData := utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to hydrate paginated records")
			return nil, &errData
		}
	}
	SetHeaders(c, data)
	return data, nil
}
