package xsnowflake

import "github.com/bwmarrin/snowflake"

// Snowflake is the default node. Initialize it once before generating IDs.
var Snowflake *snowflake.Node

// NewSnowflake initializes the default node at startup, before serving requests.
// Node IDs (0..1023 by default) must be unique across all nodes and servers.
// Recreating a node with the same ID can produce duplicate IDs.
func NewSnowflake(nodeID int) error {
	node, err := snowflake.NewNode(int64(nodeID))
	if err != nil {
		return err
	}
	Snowflake = node
	return nil
}

// NewSnowflakeID returns an ID from the initialized default node.
func NewSnowflakeID() int64 {
	return Snowflake.Generate().Int64()
}

// NewStrSnowflakeID returns a decimal ID from the initialized default node.
func NewStrSnowflakeID() string {
	return Snowflake.Generate().String()
}
