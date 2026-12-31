package ws

type Message struct {
	Client *Client
	Stream *Stream
}

type MessageCallback func(message *Message)
