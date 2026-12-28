package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/orbelle/satelle/v2/cloud"
)

const answerMost = 8 << 20

func Post(ctx context.Context, name, server, key string, p cloud.Post) (posted cloud.Posted, err error) {
	err = askOther(ctx, name, http.MethodPost, server+cloud.RequestsPath, key, p, &posted)
	return posted, err
}

func Became(ctx context.Context, name, server, key, request string) (became cloud.Became, err error) {
	err = askOther(ctx, name, http.MethodGet, server+cloud.RequestsPath+"/"+url.PathEscape(request), key, nil, &became)
	return became, err
}

func askOther(ctx context.Context, name, method, address, key string, body, into any) error {
	got := content{most: answerMost}
	if err := ask(ctx, name, method, address, key, body, &got); err != nil {
		return err
	}
	if err := json.Unmarshal(got.data, into); err != nil {
		return fmt.Errorf("the answer of %s cannot be read", name)
	}
	return nil
}
