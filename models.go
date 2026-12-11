package crmclient

type SpecialField struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

type CustomerPayload struct {
	Email         string         `json:"email"`
	IDInProject   string         `json:"id_in_project"` // Personel id (personelin sistemdeki id'si)
	Name          string         `json:"name"`
	Surname       string         `json:"surname"`
	CompanyName   string         `json:"company_name"`
	CompanyPhone  string         `json:"company_phone"`
	CompanyID     string         `json:"company_id_in_project"` // Firma id (firmanin sistemdeki id'si)
	BirthDay      string         `json:"birthday"`
	Phone         string         `json:"phone"`
	CountryCode   string         `json:"country_code"`
	IsSubUser     *bool          `json:"is_sub_user"`
	ParentUserID  string         `json:"parent_user_id"`
	SpecialFields []SpecialField `json:"special_fields"`
	CreatedAt     string         `json:"created_at"`
	AgentID       uint           `json:"agent_id"`
	AgentCode     string         `json:"agent_code"`
	CampaignCode  string         `json:"campaign_code"`
	Address       string         `json:"address,omitempty"`
	IsCompany     *bool          `json:"is_company,omitempty"`
	IsActive      *bool          `json:"is_active,omitempty"` // nil: the CRM leaves the customer's active state as it is
}

type CustomerDeletePayload struct {
	IDInProject string `json:"id_in_project"` // Personel id (personelin sistemdeki id'si)
}

type TransactionPayload struct {
	CustomerID             string                 `json:"customer_id"`
	Amount                 float64                `json:"amount"`
	TransactionIdInProject string                 `json:"transaction_id_in_project,omitempty"`
	Note                   string                 `json:"note"`
	BankInfo               int8                   `json:"bank_info,omitempty"`
	PackageKey             string                 `json:"package_key,omitempty"`
	SpecialFields          map[string]interface{} `json:"special_fields,omitempty"`
	Currency               string                 `json:"currency,omitempty"`
	IsRefund               *bool                  `json:"is_refund,omitempty"`
	CreatedAt              string                 `json:"created_at,omitempty"`
	ActionTakenBy          uint                   `json:"action_taken_by,omitempty"`
}

// HistoryAction is the kind of a history entry: the CRM's models.CustomerHistoryAction, sent as
// its number. The CRM only appends new actions, so these numbers never change.
type HistoryAction int8

const (
	HistoryNote                   HistoryAction = 0  // Not
	HistoryCalled                 HistoryAction = 1  // Arandı
	HistoryMessageSent            HistoryAction = 2  // Mesaj gönderildi
	HistoryTransferred            HistoryAction = 3  // Başka temsilciye aktarıldı
	HistorySystemNote             HistoryAction = 4  // Sistem notu
	HistorySurveyLink             HistoryAction = 5  // Anket linki gönderildi
	HistoryPasswordReminder       HistoryAction = 6  // Şifre hatırlatma
	HistoryActivationResult       HistoryAction = 7  // Aktivasyon süreci sonucu
	HistoryGroupDelete            HistoryAction = 8  // Toplu silme
	HistorySpecialDetailNote      HistoryAction = 9  // Özel detay notu
	HistoryAutoAssignedOutOfShift HistoryAction = 10 // Mesai dışı otomatik atandı
	HistoryProfileChanged         HistoryAction = 11 // Profil güncellendi
	HistoryProfileDeleted         HistoryAction = 12 // Profil silindi
	HistoryEntryUpdated           HistoryAction = 13 // Not güncellendi
	HistoryEntryDeleted           HistoryAction = 14 // Not silindi
	HistoryTransactionCreated     HistoryAction = 15 // Satış işlemi oluşturuldu
	HistoryTransactionUpdated     HistoryAction = 16 // Satış işlemi güncellendi
	HistoryTransactionDeleted     HistoryAction = 17 // Satış işlemi silindi
	HistoryTagAdded               HistoryAction = 18 // Etiket eklendi
	HistoryTagRemoved             HistoryAction = 19 // Etiket kaldırıldı
	HistoryCampaign               HistoryAction = 20 // Kampanya ataması
	HistoryImpersonated           HistoryAction = 21 // Müşteri hesabına giriş yapıldı
	HistoryRegisteredAsCustomer   HistoryAction = 22 // Üye oldu
	HistoryRemotePasswordSet      HistoryAction = 23 // Kaynak sistem şifresi değiştirildi
)

// HistoryPayload is one entry in a customer's CRM history.
type HistoryPayload struct {
	CustomerID    string        `json:"customer_id"` // the customer's id_in_project
	Action        HistoryAction `json:"action"`
	Note          string        `json:"note"`
	CreatedAt     string        `json:"created_at,omitempty"`
	ActionTakenBy uint          `json:"action_taken_by,omitempty"` // as in TransactionPayload
}

type TicketPayload struct {
	CustomerIDInProject string `json:"customer_id_in_project"` // main user id, not subuser
	Title               string `json:"title"`
	Name                string `json:"name"`
	Phone               string `json:"phone"`
	Description         string `json:"description"`
	TicketKey           string `json:"-"`
}

type SenderNamePayload struct {
	SenderName       string `json:"sender_name"`
	CustomerID       string `json:"customer_id"`
	Status           *int8  `json:"status"` // 0: pending, 1: approved, 2: rejected
	ServiceSendCount *uint  `json:"service_send_count"`
}

type SmsCancelPayload struct {
	CustomerID string `json:"customer_id"` // required
	SenderName string `json:"sender_name"` // required
	Keyword    string `json:"keyword"`     // required
	Status     *int8  `json:"status"`      // 0: pending, 1: approved, 2: rejected
	IsMailsent *bool  `json:"is_mail_sent"`
	ExpireDate string `json:"expire_date"`
}

// Table name, key and val
type TableData map[string]map[string]any
