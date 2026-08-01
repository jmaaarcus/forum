package routes

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/storage"
	"github.com/jmaaarcus/forum/pkg/utils"
)

func attachmentUploadError(c *fiber.Ctx, err error, validationMessage string) error {
	if errors.Is(err, storage.ErrInvalidFile) {
		message := strings.TrimSpace(validationMessage)
		if message == "" {
			message = strings.TrimSpace(strings.TrimPrefix(err.Error(), storage.ErrInvalidFile.Error()+":"))
		}
		if message == "" {
			message = "Attachment is invalid"
		}
		return c.Status(fiber.StatusUnprocessableEntity).JSON(
			utils.RequestErr(utils.ERR_INVALID_ENTRY, message),
		)
	}
	return c.Status(fiber.StatusInternalServerError).JSON(
		utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to store attachments"),
	)
}
