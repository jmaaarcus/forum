package message

import (
	"encoding/json"
	"sync"

	"github.com/gofiber/contrib/websocket"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/middleware"
	"github.com/jmaaarcus/forum/internal/models"
)

var (
	clients                   = make(map[*websocket.Conn]*sync.Mutex)
	clientsMutex              = &sync.RWMutex{}
	preRegistrationWriteMutex sync.Mutex
)

func AddClient(c *websocket.Conn) {
	clientsMutex.Lock()
	defer clientsMutex.Unlock()
	clients[c] = &sync.Mutex{}
}

func RemoveClient(c *websocket.Conn) {
	clientsMutex.Lock()
	defer clientsMutex.Unlock()
	delete(clients, c)
}

func SnapshotClients(socketType string) []*websocket.Conn {
	clientsMutex.RLock()
	defer clientsMutex.RUnlock()
	result := make([]*websocket.Conn, 0, len(clients))
	for client := range clients {
		if socketType == "" || client.Locals("socketType") == socketType {
			result = append(result, client)
		}
	}
	return result
}

type ErrorResp struct {
	Status  string             `json:"status"`
	Code    int                `json:"code"`
	Type    string             `json:"type"`
	Message string             `json:"message"`
	Data    *map[string]string `json:"data,omitempty"`
}

func writeMessage(c *websocket.Conn, messageType int, data []byte) error {
	clientsMutex.RLock()
	mutex := clients[c]
	clientsMutex.RUnlock()
	if mutex == nil {
		// Authentication errors can be written before the connection is registered.
		// Serialize that uncommon path as well: websocket connections permit one
		// concurrent writer, and a close/error handler may otherwise race this write.
		preRegistrationWriteMutex.Lock()
		defer preRegistrationWriteMutex.Unlock()
		return c.WriteMessage(messageType, data)
	}
	mutex.Lock()
	defer mutex.Unlock()
	return c.WriteMessage(messageType, data)
}

func ReturnError(c *websocket.Conn, errType string, message string, code int, dataOpts ...*map[string]string) {
	errorResponse := ErrorResp{Status: "failure", Code: code, Type: errType, Message: message}
	if len(dataOpts) > 0 {
		errorResponse.Data = dataOpts[0]
	}
	jsonResponse, _ := json.Marshal(errorResponse)
	_ = writeMessage(c, websocket.TextMessage, jsonResponse)
}

func ValidateAuth(db *database.DB, token string) (*models.User, *string) {
	if token == "" {
		err := "Auth bearer not set"
		return nil, &err
	}
	user, err := middleware.GetUser(token, db)
	if err != nil {
		return nil, err
	}
	return user, nil
}
