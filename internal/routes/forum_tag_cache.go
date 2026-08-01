package routes

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/models"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const forumTagCacheTTL = 60 * time.Second

type cachedForumTags struct {
	mu        sync.RWMutex
	expiresAt time.Time
	items     []models.TagStat
}

var forumTagsCache cachedForumTags

func invalidateForumTagCache() {
	forumTagsCache.mu.Lock()
	forumTagsCache.expiresAt = time.Time{}
	forumTagsCache.items = nil
	forumTagsCache.mu.Unlock()
}

func loadForumTags(ctx context.Context, db *database.DB) ([]models.TagStat, error) {
	now := time.Now()
	forumTagsCache.mu.RLock()
	if now.Before(forumTagsCache.expiresAt) && forumTagsCache.items != nil {
		items := append([]models.TagStat(nil), forumTagsCache.items...)
		forumTagsCache.mu.RUnlock()
		return items, nil
	}
	forumTagsCache.mu.RUnlock()

	forumTagsCache.mu.Lock()
	defer forumTagsCache.mu.Unlock()
	now = time.Now()
	if now.Before(forumTagsCache.expiresAt) && forumTagsCache.items != nil {
		return append([]models.TagStat(nil), forumTagsCache.items...), nil
	}

	pipeline := bson.A{
		bson.D{{Key: "$unwind", Value: "$tags"}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$tags"},
			{Key: "question_count", Value: bson.D{{Key: "$sum", Value: 1}}},
			{Key: "last_used_at", Value: bson.D{{Key: "$max", Value: "$last_activity_at"}}},
		}}},
		bson.D{{Key: "$sort", Value: bson.D{{Key: "question_count", Value: -1}, {Key: "_id", Value: 1}}}},
		bson.D{{Key: "$limit", Value: 500}},
	}
	cursor, err := db.Collection(database.Questions).Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	items := []models.TagStat{}
	if err := cursor.All(ctx, &items); err != nil {
		return nil, err
	}
	forumTagsCache.items = append([]models.TagStat(nil), items...)
	forumTagsCache.expiresAt = time.Now().Add(forumTagCacheTTL)
	return items, nil
}

func filterForumTags(items []models.TagStat, search string, limit int) []models.TagStat {
	search = strings.ToLower(strings.TrimSpace(search))
	result := make([]models.TagStat, 0, min(limit, len(items)))
	for _, item := range items {
		if search != "" && !strings.Contains(strings.ToLower(item.Name), search) {
			continue
		}
		result = append(result, item)
		if len(result) == limit {
			break
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].QuestionCount == result[j].QuestionCount {
			return result[i].Name < result[j].Name
		}
		return result[i].QuestionCount > result[j].QuestionCount
	})
	return result
}
