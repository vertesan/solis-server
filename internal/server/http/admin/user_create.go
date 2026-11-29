package admin

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/server/http/internal/diver"
	"github.com/vertesan/solis-server/internal/utils"

	"github.com/goccy/go-json"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type UserCreateRequest struct {
	PublicUserId string `json:"publicUserId,omitempty"`
	ServerUserId string `json:"serverUserId,omitempty"`
	Password     string `json:"password,omitempty"`
}

type UserCreateResponse struct {
	PublicUserId string `json:"publicUserId,omitempty"`
	ServerUserId string `json:"serverUserId,omitempty"`
	Password     string `json:"password,omitempty"`
}

var CreateUser fiber.Handler = func(c fiber.Ctx) error {
	request := &UserCreateRequest{}
	if err := json.Unmarshal(c.Body(), request); err != nil {
		return fiber.NewError(400, fmt.Sprintf("decode user creation request: %s", diver.JSONErrorDescription(err)))
	}
	var publicUserId string
	if request.PublicUserId != "" {
		publicUserId = request.PublicUserId
	} else {
		publicUserId = strings.ToUpper(utils.RandomString(8))
	}
	var serverUserId string
	if request.ServerUserId != "" {
		parsed, err := uuid.Parse(request.ServerUserId)
		if err != nil {
			return fiber.NewError(400, "serverUserId must be a valid UUID")
		}
		serverUserId = parsed.String()
	} else {
		serverUserId = uuid.NewString()
	}
	var password string
	if request.Password == "" {
		password = utils.RandomString(10)
	} else {
		if !regexp.MustCompile(`^[a-zA-Z0-9]{8,16}$`).Match([]byte(request.Password)) {
			return fiber.NewError(400, "password must be alphanumeric characters within the length of 8 - 16")
		}
		password = request.Password
	}

	release, err := user.LockAccountFiles(c, publicUserId)
	if err != nil {
		return err
	}
	defer release()
	err = user.CreateUser(c, publicUserId, serverUserId, password)
	if err != nil {
		return fiber.NewError(500, fmt.Sprintf("create user: %v", err))
	}

	return c.JSON(&UserCreateResponse{
		PublicUserId: publicUserId,
		ServerUserId: serverUserId,
		Password:     password,
	})
}
