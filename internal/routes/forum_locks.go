package routes

import (
	"hash/fnv"
	"sync"
)

const forumMutationLockStripes = 256

var forumMutationLocks [forumMutationLockStripes]sync.Mutex

// lockForumMutation serializes denormalized forum updates that span multiple
// MongoDB collections. It prevents score and accepted-answer drift inside one
// API process without requiring MongoDB transactions.
func lockForumMutation(key string) func() {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(key))
	lock := &forumMutationLocks[hash.Sum32()%forumMutationLockStripes]
	lock.Lock()
	return lock.Unlock
}
