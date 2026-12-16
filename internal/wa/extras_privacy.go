package wa

import (
	"context"
	"fmt"
	"time"

	"go.mau.fi/whatsmeow/types"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// valores aceitos pelo servidor para cada campo (conforme types.PrivacySettingType da whatsmeow)
var privacyAllowed = map[string][]types.PrivacySetting{
	"last":         {types.PrivacySettingAll, types.PrivacySettingContacts, types.PrivacySettingContactBlacklist, types.PrivacySettingNone},
	"status":       {types.PrivacySettingAll, types.PrivacySettingContacts, types.PrivacySettingContactBlacklist, types.PrivacySettingNone},
	"profile":      {types.PrivacySettingAll, types.PrivacySettingContacts, types.PrivacySettingContactBlacklist, types.PrivacySettingNone},
	"groupadd":     {types.PrivacySettingAll, types.PrivacySettingContacts, types.PrivacySettingContactBlacklist, types.PrivacySettingNone},
	"readreceipts": {types.PrivacySettingAll, types.PrivacySettingNone},
	"online":       {types.PrivacySettingAll, types.PrivacySettingMatchLastSeen},
	"calladd":      {types.PrivacySettingAll, types.PrivacySettingKnown},
}

// GetPrivacy lê as configurações de privacidade no servidor.
func (c *Client) GetPrivacy(ctx context.Context) (*model.Privacy, error) {
	cli, err := c.readyWA()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	s, err := cli.TryFetchPrivacySettings(ctx, true)
	if err != nil {
		return nil, ptErr("lendo a privacidade", err)
	}
	return &model.Privacy{
		LastSeen:     model.PrivacyValue(s.LastSeen),
		Online:       model.PrivacyValue(s.Online),
		ProfilePhoto: model.PrivacyValue(s.Profile),
		About:        model.PrivacyValue(s.Status),
		ReadReceipts: model.PrivacyValue(s.ReadReceipts),
		GroupAdd:     model.PrivacyValue(s.GroupAdd),
		CallAdd:      model.PrivacyValue(s.CallAdd),
	}, nil
}

// SetPrivacy altera um campo ("last", "online", "profile", "status", "readreceipts", "groupadd", "calladd").
func (c *Client) SetPrivacy(ctx context.Context, field string, value model.PrivacyValue) error {
	allowed, ok := privacyAllowed[field]
	if !ok {
		return fmt.Errorf(i18n.T("campo de privacidade desconhecido: %q"), field)
	}
	v := types.PrivacySetting(value)
	valid := false
	for _, a := range allowed {
		if a == v {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf(i18n.T("valor %q não é aceito para %q"), value, field)
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	if _, err := cli.SetPrivacySetting(ctx, types.PrivacySettingType(field), v); err != nil {
		return ptErr("alterando a privacidade", err)
	}
	return nil
}
