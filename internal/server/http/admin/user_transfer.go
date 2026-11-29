package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/vertesan/solis-server/internal/makino/usertransfer"
)

type UserTransferRequest struct {
	StageID  string    `json:"stageId"`
	Deadline time.Time `json:"deadline"`
	usertransfer.Operation
}

func TransferUser(c fiber.Ctx) error {
	var req UserTransferRequest
	decoder := json.NewDecoder(bytes.NewReader(c.Body()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return fiber.NewError(fiber.StatusBadRequest, "invalid user transfer request")
	}
	path, err := usertransfer.StagedArchivePath(req.StageID)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	// Fiber does not propagate the CLI's context when its HTTP request ends.
	// Carry the operation deadline through database work and account lock waits.
	if req.Deadline.IsZero() {
		return fiber.NewError(fiber.StatusBadRequest, "missing transfer deadline")
	}
	ctx, cancel := context.WithDeadline(c, req.Deadline)
	defer cancel()
	result, err := req.Run(ctx, path, false)
	if err != nil {
		return fmt.Errorf("user transfer %s failed: %w", req.StageID, err)
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(result)
}
