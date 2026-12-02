// MM-1.3: endpointlar modullarga ko'chdi; cmd/ va e2e ishlatadigan eski
// httpapi nomlari shu yerda modulga yo'naltiriladi.
package httpapi

import (
	"context"

	"chustapp/internal/modules/flow/flowhttp"
	"chustapp/internal/modules/identity/identityhttp"
	"chustapp/internal/modules/qurt/qurthttp"
)

// FlowBlobs — flow modulida.
var FlowBlobs = flowhttp.FlowBlobs

// ShopQurtSync — qurthttp modulida.
type ShopQurtSync = qurthttp.ShopQurtSync

// ShopQurtStoreIDs — faol qurt do'konlari (ResyncAll uchun); qoida qurt modulida.
func (s *Server) ShopQurtStoreIDs(ctx context.Context) ([]string, error) {
	return (&qurthttp.HTTP{StoreNames: s.storeNames}).ShopQurtStoreIDs(ctx)
}

// AvatarStore — identityhttp modulida.
type AvatarStore = identityhttp.AvatarStore

// ParseQAKeyHash — identityhttp modulida.
var ParseQAKeyHash = identityhttp.ParseQAKeyHash
