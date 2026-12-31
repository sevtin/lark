# apps/gateway/cmd

短入口：解析 -cfg、调用 config.Load、运行 di.NewApp；不放业务、连接或消息发送逻辑。
运行：`go run ./apps/gateway/cmd -cfg configs/gateway.yaml`。
需要 Kafka 与 AES-128-GCM 密钥，配置与令牌准备见 apps/gateway/readme.md。
