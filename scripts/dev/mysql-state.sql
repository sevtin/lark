-- 同一空库初始化会话域和消息域的共同数据代次，重启不变。
SET @swallow_epoch = UUID();
INSERT INTO chat.service_state (id, epoch, schema_ver) VALUES (1, @swallow_epoch, 17);
INSERT INTO message.service_state (id, epoch, schema_ver) VALUES (1, @swallow_epoch, 17);
