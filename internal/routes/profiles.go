package routes

import (
	"regexp"

	"context"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/handlers"
	"github.com/jmaaarcus/forum/internal/middleware"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/paginator"
	"github.com/jmaaarcus/forum/internal/schemas"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// @Summary Retrieve cities based on query params
// @Description This endpoint retrieves the first 10 cities that matches the query params
// @Tags Profiles
// @Param name query string false "City name"
// @Success 200 {object} schemas.CitiesResponseSchema
// @Router /profiles/cities [get]
func (endpoint Endpoint) RetrieveCities(c *fiber.Ctx) error {
	db := endpoint.DB
	name := regexp.MustCompile(`[^\w\s]`).ReplaceAllString(c.Query("name"), "")
	ctx, cancel := db.Context()
	defer cancel()
	filter := bson.M{}
	if name != "" {
		filter["name"] = bson.M{"$regex": regexp.QuoteMeta(name), "$options": "i"}
	}
	cursor, err := db.Collection(database.Cities).Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "name", Value: 1}}).SetLimit(10))
	if err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to fetch cities"))
	}
	defer cursor.Close(ctx)
	cities := []models.City{}
	if err := cursor.All(ctx, &cities); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to decode cities"))
	}
	for i := range cities {
		if err := handlers.HydrateCity(ctx, db, &cities[i]); err != nil {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load city details"))
		}
	}
	message := "Cities Fetched"
	if len(cities) == 0 {
		message = "No match found"
	}
	return c.Status(200).JSON(schemas.CitiesResponseSchema{ResponseSchema: middleware.OKResponse(message), Data: cities}.Init())
}

// @Summary Retrieve Users
// @Description This endpoint retrieves a paginated list of users
// @Tags Profiles
// @Param page query int false "Current Page" default(1)
// @Success 200 {object} schemas.ProfilesResponseSchema
// @Router /profiles [get]
// @Security BearerAuth
func (endpoint Endpoint) RetrieveUsers(c *fiber.Ctx) error {
	db := endpoint.DB
	current := middleware.RequestUser(c)
	and := make([]bson.M, 0)
	if current != nil {
		and = append(and, bson.M{"_id": bson.M{"$ne": current.ID}})
	}
	if search := regexp.MustCompile(`[^\w\s@.-]`).ReplaceAllString(c.Query("q"), ""); search != "" {
		rx := bson.M{"$regex": regexp.QuoteMeta(search), "$options": "i"}
		and = append(and, bson.M{"$or": bson.A{bson.M{"username": rx}, bson.M{"first_name": rx}, bson.M{"last_name": rx}}})
	}
	if cityID := c.Query("city_id"); cityID != "" {
		parsed, e := utils.ParseUUID(cityID)
		if e != nil {
			return c.Status(400).JSON(e)
		}
		and = append(and, bson.M{"city_id": *parsed})
	}
	if cityName := regexp.MustCompile(`[^\w\s.-]`).ReplaceAllString(c.Query("city"), ""); cityName != "" {
		ctx, cancel := db.Context()
		cur, err := db.Collection(database.Cities).Find(ctx, bson.M{"name": bson.M{"$regex": regexp.QuoteMeta(cityName), "$options": "i"}}, options.Find().SetProjection(bson.M{"_id": 1}))
		ids := []uuid.UUID{}
		if err != nil {
			cancel()
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to search cities"))
		}
		var cities []models.City
		if err := cur.All(ctx, &cities); err != nil {
			_ = cur.Close(ctx)
			cancel()
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to decode cities"))
		}
		_ = cur.Close(ctx)
		cancel()
		for _, v := range cities {
			ids = append(ids, v.ID)
		}
		and = append(and, bson.M{"city_id": bson.M{"$in": ids}})
	}
	filter := bson.M{}
	if len(and) == 1 {
		filter = and[0]
	} else if len(and) > 1 {
		filter = bson.M{"$and": and}
	}
	query := &paginator.MongoQuery{Collection: db.Collection(database.Users), Filter: filter, Options: options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}), After: func(ctx context.Context, d any) error { return handlers.HydrateUsers(ctx, db, *d.(*[]models.User)) }}
	users := []models.User{}
	page, e := paginator.PaginateDB(query, c, &users)
	if e != nil {
		return c.Status(paginator.ErrorStatus(e)).JSON(e)
	}
	return c.Status(200).JSON(schemas.ProfilesResponseSchema{ResponseSchema: middleware.OKResponse("Users fetched"), Data: schemas.ProfilesResponseDataSchema{PaginatedResponseDataSchema: *page, Items: users}.Init()})
}

// @Summary Retrieve User Profile
// @Description This endpoint retrieves a user profile
// @Tags Profiles
// @Param username path string true "Username of user"
// @Success 200 {object} schemas.ProfileResponseSchema
// @Router /profiles/profile/{username} [get]
func (endpoint Endpoint) RetrieveUserProfile(c *fiber.Ctx) error {
	db := endpoint.DB
	username := c.Params("username")

	ctx, cancel := db.Context()
	defer cancel()
	user, findErr := handlers.FindUserByUsername(ctx, db, username)
	if findErr != nil || user.ID == nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "No user with that username"))
	}

	// Return User
	response := schemas.ProfileResponseSchema{
		ResponseSchema: middleware.OKResponse("User details fetched"),
		Data:           user.Init(),
	}
	return c.Status(200).JSON(response)
}

func (endpoint Endpoint) RetrieveCurrentUser(c *fiber.Ctx) error {
	user := middleware.RequestUser(c)
	response := schemas.ProfileResponseSchema{
		ResponseSchema: middleware.OKResponse("Current user fetched"),
		Data:           user.InitPrivate(),
	}
	return c.Status(200).JSON(response)
}

// @Summary Update User Profile
// @Description This endpoint updates a user profile
// @Tags Profiles
// @Param profile body schemas.ProfileUpdateSchema true "Profile object"
// @Success 200 {object} schemas.ProfileResponseSchema
// @Router /profiles/profile [patch]
// @Security BearerAuth
func (endpoint Endpoint) UpdateProfile(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	data := schemas.ProfileUpdateSchema{}
	if errCode, errData := utils.ValidateRequest(c, &data); errData != nil {
		return c.Status(*errCode).JSON(errData)
	}

	if data.CityID != nil {
		ctx, cancel := db.Context()
		var city models.City
		findErr := db.FindOne(ctx, database.Cities, bson.M{"_id": *data.CityID}, &city)
		cancel()
		if findErr != nil || city.ID == nil {
			return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Invalid entry", map[string]string{"city_id": "No city with that ID"}))
		}
		user.CityId = &city.ID
		user.CityObj = &city
	}

	user = data.SetValues(user)
	ctx, cancel := db.Context()
	defer cancel()
	user.UpdatedAt = time.Now().UTC()
	if err := db.ReplaceByID(ctx, database.Users, user.ID, user); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update profile"))
	}
	return c.Status(200).JSON(schemas.ProfileResponseSchema{
		ResponseSchema: middleware.OKResponse("User updated"),
		Data:           user.InitPrivate(),
	})
}

func (endpoint Endpoint) DeleteUser(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	data := schemas.DeleteUserSchema{}

	// Validate request
	if errCode, errData := utils.ValidateRequest(c, &data); errData != nil {
		return c.Status(*errCode).JSON(errData)
	}

	// Check if password is valid
	if !utils.CheckPasswordHash(data.Password, user.Password) {
		data := map[string]string{
			"password": "Incorrect password",
		}
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Invalid Entry", data))
	}

	ctx, cancel := db.Context()
	defer cancel()
	if err := deleteUserCascade(ctx, db, *user); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to delete account"))
	}
	return c.Status(200).JSON(middleware.OKResponse("User deleted"))
}
