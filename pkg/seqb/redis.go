package seqb

import (
	"errors"
	"reflect"

	"github.com/redis/go-redis/v9"
)

// Require fail-closed clients without changing caller-owned options.
func validateRedis(client redis.UniversalClient) error {
	if client == nil {
		return errors.New("Redis client is required in fast mode")
	}
	value := reflect.ValueOf(client)
	if value.Kind() == reflect.Ptr && value.IsNil() {
		return errors.New("Redis client is nil")
	}
	switch client := client.(type) {
	case *redis.Client:
		if client.Options().MaxRetries != 0 {
			return errors.New("create Redis client with MaxRetries: -1")
		}
	case *redis.ClusterClient:
		options := client.Options()
		if options.MaxRetries > 0 || options.MaxRedirects != 0 {
			return errors.New("create Redis Cluster client with MaxRetries: -1 and MaxRedirects: -1")
		}
		if options.ReadOnly {
			return errors.New("Redis Cluster must route seq operations to primaries")
		}
	}
	return nil
}
