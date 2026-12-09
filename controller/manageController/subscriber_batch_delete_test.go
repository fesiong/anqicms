package manageController

import (
	"reflect"
	"testing"

	"kandaoni.com/anqicms/request"
)

// 订阅列表批量删除：后端要同时接受单个 id 和 ids 数组，去重并忽略非正数。
func TestSubscriberDeleteIDs(t *testing.T) {
	cases := []struct {
		name string
		req  request.SubscriberDeleteRequest
		want []int64
	}{
		{"single id", request.SubscriberDeleteRequest{Id: 7}, []int64{7}},
		{"ids list", request.SubscriberDeleteRequest{Ids: []uint{3, 5}}, []int64{3, 5}},
		{"both", request.SubscriberDeleteRequest{Id: 7, Ids: []uint{3, 5}}, []int64{7, 3, 5}},
		{"dedup", request.SubscriberDeleteRequest{Id: 3, Ids: []uint{3, 9}}, []int64{3, 9}},
		{"empty", request.SubscriberDeleteRequest{}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := subscriberDeleteIDs(tc.req)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
