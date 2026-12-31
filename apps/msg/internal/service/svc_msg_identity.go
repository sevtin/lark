package service

import "errors"

// HTTP owns binding validation. RPC still requires an explicit caller identity;
// protobuf GetUid also safely handles a typed nil request.
func requireUID(req interface{ GetUid() int64 }) error {
	if req == nil || req.GetUid() <= 0 {
		return errors.New("无效请求或用户身份")
	}
	return nil
}
