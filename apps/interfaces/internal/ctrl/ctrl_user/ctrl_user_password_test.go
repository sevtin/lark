package ctrl_user

import (
	"github.com/gin-gonic/gin/binding"
	pb "lark/pkg/proto/pb_user"
	"testing"
)

func TestPasswordRequestsRequireLowercaseMD5(t *testing.T) {
	if err := RegisterValidation(); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"e10adc3949ba59abbe56e057f20f883e", "plain-password", "E10ADC3949BA59ABBE56E057F20F883E", "e10adc3949ba59abbe56e057f20f883g", ""} {
		requests := []any{
			&pb.SignUpReq{CountryCode: "+86", Phone: "13900000001", Code: "666666", Password: value, DeviceId: "test-device", Platform: 5},
			&pb.SignInReq{CountryCode: "+86", Phone: "13900000001", Password: value, DeviceId: "test-device", Platform: 5},
			&pb.ResetPasswordReq{CountryCode: "+86", Phone: "13900000001", Code: "666666", Password: value},
			&pb.UpdatePasswordReq{OldPassword: value, Password: value},
			&pb.DeleteReq{Password: value},
		}
		for _, request := range requests {
			err := binding.Validator.ValidateStruct(request)
			if (err == nil) != (value == "e10adc3949ba59abbe56e057f20f883e") {
				t.Fatalf("%T password validation mismatch", request)
			}
		}
	}
}
