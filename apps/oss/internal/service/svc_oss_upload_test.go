package service

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"lark/pkg/proto/pb_oss"
)

type uploadTestStorage struct {
	saves int
}

func (s *uploadTestStorage) Save(context.Context, string, []byte) (string, error) {
	s.saves++
	return "test-resource", nil
}

func (*uploadTestStorage) Exists(string) (bool, error) { return true, nil }
func (*uploadTestStorage) URL(id string) string        { return "https://files.example.test/" + id }

func TestImageUploadsRejectTruncatedContentBeforeStorage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3, 4))
	encoders := []struct {
		name   string
		encode func(*bytes.Buffer) error
	}{
		{"png", func(b *bytes.Buffer) error { return png.Encode(b, img) }},
		{"jpeg", func(b *bytes.Buffer) error { return jpeg.Encode(b, img, nil) }},
		{"gif", func(b *bytes.Buffer) error { return gif.Encode(b, img, nil) }},
	}
	for _, encoder := range encoders {
		t.Run(encoder.name, func(t *testing.T) {
			var encoded bytes.Buffer
			if err := encoder.encode(&encoded); err != nil {
				t.Fatal(err)
			}
			content := encoded.Bytes()
			// 找到图片头已完整、像素内容仍不完整的前缀，避免仅验证未知格式。
			var truncated []byte
			for end := 1; end < len(content); end++ {
				if _, _, err := image.DecodeConfig(bytes.NewReader(content[:end])); err == nil {
					truncated = content[:end]
					break
				}
			}
			if truncated == nil {
				t.Fatal("fixture has no valid header prefix")
			}
			for _, avatar := range []bool{false, true} {
				store := &uploadTestStorage{}
				svc := NewOSSService(store)
				upload := svc.UploadImage
				if avatar {
					upload = svc.UploadAvatar
				}
				resp, err := upload(context.Background(), &pb_oss.UploadReq{Uid: 7, FileName: "truncated." + encoder.name, Content: truncated})
				if err != nil || resp.GetCode() == 0 || resp.GetData() != nil || store.saves != 0 {
					t.Fatalf("truncated image published (avatar=%v): response=%v err=%v saves=%d", avatar, resp, err, store.saves)
				}
				resp, err = upload(context.Background(), &pb_oss.UploadReq{Uid: 7, FileName: "valid." + encoder.name, Content: content})
				if err != nil || resp.GetCode() != 0 || resp.GetData().GetWidth() != 3 || resp.GetData().GetHeight() != 4 || store.saves != 1 {
					t.Fatalf("valid image rejected (avatar=%v): response=%v err=%v saves=%d", avatar, resp, err, store.saves)
				}
			}
		})
	}
}

func TestImageUploadsRejectIncompleteAnimatedGIF(t *testing.T) {
	frame := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black, color.White})
	var encoded bytes.Buffer
	if err := gif.EncodeAll(&encoded, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{1, 1}}); err != nil {
		t.Fatal(err)
	}
	content := encoded.Bytes()
	store := &uploadTestStorage{}
	svc := NewOSSService(store)
	resp, err := svc.UploadImage(context.Background(), &pb_oss.UploadReq{Uid: 7, FileName: "animated.gif", Content: content[:len(content)-1]})
	if err != nil || resp.GetCode() == 0 || store.saves != 0 {
		t.Fatalf("incomplete animation published: response=%v err=%v saves=%d", resp, err, store.saves)
	}
	resp, err = svc.UploadImage(context.Background(), &pb_oss.UploadReq{Uid: 7, FileName: "animated.gif", Content: content})
	if err != nil || resp.GetCode() != 0 || store.saves != 1 {
		t.Fatalf("valid animation rejected: response=%v err=%v saves=%d", resp, err, store.saves)
	}
}
