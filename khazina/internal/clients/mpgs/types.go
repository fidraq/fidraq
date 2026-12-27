package mpgs

import "encoding/json"

type SessionResponse struct {
	Session       Session       `json:"session"`
	SourceOfFunds SourceOfFunds `json:"sourceOfFunds"`
}

type Session struct {
	ID           string `json:"id"`
	UpdateStatus string `json:"updateStatus"`
}

type SessionRef struct {
	ID string `json:"id"`
}

type InitiateAuthenticationRequest struct {
	APIOperation   string                 `json:"apiOperation"`
	Authentication InitiateAuthentication `json:"authentication"`
	Order          OrderRequest           `json:"order"`
	Session        SessionRef             `json:"session"`
}

type InitiateAuthentication struct {
	Channel string `json:"channel"`
	Purpose string `json:"purpose"`
}

type AuthenticatePayerRequest struct {
	APIOperation   string        `json:"apiOperation"`
	Authentication PayerRedirect `json:"authentication"`
	Device         Device        `json:"device"`
	Order          OrderRequest  `json:"order"`
	Session        SessionRef    `json:"session"`
	Customer       *Customer     `json:"customer,omitempty"`
	SourceOfFunds  *NamedFunds   `json:"sourceOfFunds,omitempty"`
}

type Customer struct {
	Email       string `json:"email,omitempty"`
	MobilePhone string `json:"mobilePhone,omitempty"`
}

type NamedFunds struct {
	Provided NamedProvided `json:"provided"`
}

type NamedProvided struct {
	Card NamedCard `json:"card"`
}

type NamedCard struct {
	NameOnCard string `json:"nameOnCard"`
}

type PayerRedirect struct {
	RedirectResponseURL string `json:"redirectResponseUrl"`
}

type Device struct {
	Browser        string         `json:"browser,omitempty"`
	BrowserDetails BrowserDetails `json:"browserDetails"`
	IPAddress      string         `json:"ipAddress,omitempty"`
}

type BrowserDetails struct {
	ChallengeWindowSize string `json:"3DSecureChallengeWindowSize"`
	AcceptHeaders       string `json:"acceptHeaders"`
	ColorDepth          int    `json:"colorDepth"`
	JavaEnabled         bool   `json:"javaEnabled"`
	Language            string `json:"language"`
	ScreenHeight        int    `json:"screenHeight"`
	ScreenWidth         int    `json:"screenWidth"`
	TimeZone            int    `json:"timeZone"`
}

type PayRequest struct {
	APIOperation   string            `json:"apiOperation"`
	Authentication PayAuthentication `json:"authentication"`
	Device         *PayDevice        `json:"device,omitempty"`
	Order          OrderRequest      `json:"order"`
	Session        SessionRef        `json:"session"`
}

type PayAuthentication struct {
	TransactionID string `json:"transactionId"`
}

type PayDevice struct {
	IPAddress string `json:"ipAddress,omitempty"`
}

type OrderRequest struct {
	Amount              string `json:"amount,omitempty"`
	Currency            string `json:"currency"`
	Reference           string `json:"reference,omitempty"`
	AcceptPartialAmount *bool  `json:"acceptPartialAmount,omitempty"`
	NotificationURL     string `json:"notificationUrl,omitempty"`
}

type TransactionResponse struct {
	Result         string         `json:"result"`
	Response       ResponseCodes  `json:"response"`
	Order          Order          `json:"order"`
	Transaction    Transaction    `json:"transaction"`
	Authentication Authentication `json:"authentication"`
	SourceOfFunds  SourceOfFunds  `json:"sourceOfFunds"`
}

type ResponseCodes struct {
	GatewayCode           string `json:"gatewayCode"`
	GatewayRecommendation string `json:"gatewayRecommendation"`
}

type Order struct {
	ID                   string      `json:"id"`
	Amount               json.Number `json:"amount"`
	Currency             string      `json:"currency"`
	Status               string      `json:"status"`
	AuthenticationStatus string      `json:"authenticationStatus"`
	TotalCapturedAmount  json.Number `json:"totalCapturedAmount"`
}

type Transaction struct {
	ID                   string      `json:"id"`
	Type                 string      `json:"type"`
	Amount               json.Number `json:"amount"`
	Currency             string      `json:"currency"`
	AuthenticationStatus string      `json:"authenticationStatus"`
}

type Authentication struct {
	ThreeDS          ThreeDS  `json:"3ds"`
	ThreeDS2         ThreeDS2 `json:"3ds2"`
	PayerInteraction string   `json:"payerInteraction"`
	Redirect         Redirect `json:"redirect"`
}

type ThreeDS struct {
	AcsEci string `json:"acsEci"`
}

type ThreeDS2 struct {
	TransactionStatus string `json:"transactionStatus"`
	StatusReasonCode  string `json:"statusReasonCode"`
	MethodSupported   string `json:"methodSupported"`
	MethodCompleted   bool   `json:"methodCompleted"`
}

type Redirect struct {
	CustomizedHTML CustomizedHTML `json:"customizedHtml"`
}

type CustomizedHTML struct {
	ThreeDS2 Challenge `json:"3ds2"`
}

type Challenge struct {
	AcsURL         string `json:"acsUrl"`
	CReq           string `json:"cReq"`
	MethodURL      string `json:"methodUrl"`
	MethodPostData string `json:"methodPostData"`
}

type SourceOfFunds struct {
	Type     string   `json:"type"`
	Provided Provided `json:"provided"`
}

type Provided struct {
	Card *Card `json:"card"`
}

type Card struct {
	Brand             string `json:"brand"`
	LocalBrand        string `json:"localBrand"`
	Scheme            string `json:"scheme"`
	FundingMethod     string `json:"fundingMethod"`
	Number            string `json:"number"`
	IssuerCountryCode string `json:"issuerCountryCode"`
	Expiry            Expiry `json:"expiry"`
	SecurityCode      string `json:"securityCode"`
}

type Expiry struct {
	Month string `json:"month"`
	Year  string `json:"year"`
}

type PaymentOptionsResponse struct {
	PaymentTypes PaymentTypes `json:"paymentTypes"`
}

type PaymentTypes struct {
	Card *CardOptions `json:"card"`
}

type CardOptions struct {
	CardTypes  []CardType       `json:"cardTypes"`
	Currencies []CurrencyOption `json:"currencies"`
}

type CardType struct {
	CardType string `json:"cardType"`
}

type CurrencyOption struct {
	Currency string `json:"currency"`
}
