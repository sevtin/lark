package ctrl_conversation

import conversation_client "lark/apps/conversation/client"

type ConversationCtrl struct {
	client conversation_client.ConversationClient
}

func NewConversationCtrl(client conversation_client.ConversationClient) *ConversationCtrl {
	return &ConversationCtrl{client: client}
}
