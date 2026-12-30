package hubcore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Store: products and orders. A product is a ready-made plan (volume or
// unlimited, days, IP limit, inbounds, price) sold by the owner or by one
// representative. An order is a request for a product (a new client, or a
// renewal of an existing one); fulfilling it creates or extends the client
// in one transaction. Orders sold by a representative are paid from that
// representative's credit exactly like a hand-made client, so the shop can
// never mint service. Payment collection itself is manual (or a bot later):
// the panel records the amount, it does not move money.

const shopSchema = `
CREATE TABLE IF NOT EXISTS products (
  id TEXT PRIMARY KEY,
  seller TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  plan TEXT NOT NULL CHECK(plan IN ('volume','unlimited')),
  gb INTEGER NOT NULL DEFAULT 0,
  days INTEGER NOT NULL,
  max_ips INTEGER NOT NULL DEFAULT 0,
  inbounds TEXT NOT NULL DEFAULT '',
  price INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','published','archived')),
  first_use INTEGER NOT NULL DEFAULT 1,
  created_unix INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS orders (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  product_id TEXT NOT NULL,
  seller TEXT NOT NULL DEFAULT '',
  buyer TEXT NOT NULL DEFAULT '',
  client_email TEXT NOT NULL DEFAULT '',
  renew INTEGER NOT NULL DEFAULT 0,
  amount INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','fulfilled','cancelled')),
  note TEXT NOT NULL DEFAULT '',
  created_unix INTEGER NOT NULL,
  done_unix INTEGER NOT NULL DEFAULT 0,
  done_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS orders_seller ON orders(seller, id);
`

// Product is a plan for sale.
type Product struct {
	ID       string   `json:"id"`
	Seller   string   `json:"seller"` // "" = owner
	Name     string   `json:"name"`
	Plan     string   `json:"plan"`
	GB       int64    `json:"gb"`
	Days     int64    `json:"days"`
	MaxIPs   int      `json:"max_ips"`
	Inbounds []string `json:"inbounds"`
	Price    int64    `json:"price"`
	Status   string   `json:"status"`
	FirstUse bool     `json:"first_use"`
	// PriceStars > 0 sells it for Telegram Stars (paid and delivered at once).
	PriceStars int64 `json:"price_stars"`
	// Category groups products in the bot's shop ("" = none).
	Category string `json:"category"`
	// NoRenew hides it from renewals (only new purchases); PerBuyer > 0 caps
	// how many new services one customer may buy.
	NoRenew  bool `json:"no_renew"`
	PerBuyer int  `json:"per_buyer"`
	// Sort orders products inside the shop (lower first).
	Sort int `json:"sort"`
}

// Order is a purchase request.
type Order struct {
	ID          int64  `json:"id"`
	ProductID   string `json:"product_id"`
	ProductName string `json:"product_name"`
	Seller      string `json:"seller"`
	Buyer       string `json:"buyer"`
	ClientEmail string `json:"client_email"`
	Renew       bool   `json:"renew"`
	Amount      int64  `json:"amount"`
	Status      string `json:"status"`
	Note        string `json:"note"`
	CreatedUnix int64  `json:"created_unix"`
	DoneUnix    int64  `json:"done_unix"`
	DoneBy      string `json:"done_by"`
	Method      string `json:"method"` // manual | stars | wallet
	Stars       int64  `json:"stars"`
	// Discount code taken off the price (toman), and the card receipt.
	DiscountCode string `json:"discount_code"`
	Discount     int64  `json:"discount"`
	Receipt      string `json:"-"`
	HasReceipt   bool   `json:"has_receipt"`
	ReceiptUnix  int64  `json:"receipt_unix"`
}

func (s *Store) ensureShopSchema() error {
	if _, err := s.db.Exec(shopSchema); err != nil {
		return err
	}
	for _, c := range [][3]string{{"products", "category", "TEXT NOT NULL DEFAULT ''"}, {"products", "no_renew", "INTEGER NOT NULL DEFAULT 0"}, {"products", "per_buyer", "INTEGER NOT NULL DEFAULT 0"}, {"products", "sort", "INTEGER NOT NULL DEFAULT 0"}} {
		if err := s.addColumn(c[0], c[1], c[2]); err != nil {
			return err
		}
	}
	if err := s.addColumn("reps", "manage_products", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE reps SET manage_products=0 WHERE parent_id<>'' AND manage_products<>0`)
	return err
}

// canSell: the owner sells anything; a representative only its own items.
func canSell(p Principal, seller string) bool {
	return p.Role == "owner" || (p.Role == "rep" && p.RepID != "" && p.RepID == seller)
}

// PutProduct creates or edits a product. Owners may create products for any
// representative; a representative needs the manage_products grant and its
// product must fit its policy.
func (s *Store) PutProduct(ctx context.Context, by Principal, p Product) error {
	p.Category = strings.TrimSpace(p.Category)
	if !idRE.MatchString(p.ID) || p.Name == "" || len(p.Name) > 120 || p.Days <= 0 || p.Days > 3650 || p.MaxIPs < 0 || p.Price < 0 || p.PriceStars < 0 || p.PriceStars > 100000 ||
		len(p.Category) > 40 || p.PerBuyer < 0 || p.PerBuyer > 1000 {
		return ErrInvalid
	}
	if p.Plan != "volume" && p.Plan != "unlimited" {
		return ErrInvalid
	}
	if p.Plan == "volume" && p.GB <= 0 {
		return fmt.Errorf("%w: a volume product needs GB", ErrInvalid)
	}
	if p.Plan == "unlimited" {
		p.GB = 0
	}
	switch p.Status {
	case "":
		p.Status = "draft"
	case "draft", "published", "archived":
	default:
		return ErrInvalid
	}
	if by.Role == "rep" {
		if p.Seller == "" {
			p.Seller = by.RepID
		}
		if err := s.repMayStock(ctx, by, p.Seller); err != nil {
			return err
		}
	}
	if p.Seller != "" {
		pol, err := s.RepPolicyOf(ctx, p.Seller)
		if err != nil {
			return fmt.Errorf("%w: unknown seller", ErrInvalid)
		}
		if err := s.canManageProducts(ctx, by); err != nil {
			return err
		}
		if p.Plan == "unlimited" && !pol.AllowUnlimited {
			return fmt.Errorf("%w: unlimited plans are not allowed for this seller", ErrPolicy)
		}
		if pol.MaxDays > 0 && p.Days > pol.MaxDays {
			return fmt.Errorf("%w: the longest term allowed is %d days", ErrPolicy, pol.MaxDays)
		}
		if pol.MaxClientGB > 0 && p.GB > pol.MaxClientGB {
			return fmt.Errorf("%w: the largest volume allowed is %d GB", ErrPolicy, pol.MaxClientGB)
		}
		if by.Role == "rep" && by.RepID == p.Seller && p.Status == "published" {
			// A sub-seller's own plan: never below its reseller's floor.
			if err := s.subPlanFloor(ctx, p.Seller, p); err != nil {
				return err
			}
		}
		if len(pol.Inbounds) > 0 {
			ok := map[string]bool{}
			for _, t := range pol.Inbounds {
				ok[t] = true
			}
			for _, t := range p.Inbounds {
				if !ok[t] {
					return fmt.Errorf("%w: inbound %q is not allowed", ErrPolicy, t)
				}
			}
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var cur, curSeller string
	var rowid any // NULL keeps an existing row's id
	err = tx.QueryRowContext(ctx, `SELECT status,seller FROM products WHERE id=?`, p.ID).Scan(&cur, &curSeller)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id, err := newRowID(ctx, tx, "products")
		if err != nil {
			return err
		}
		rowid = id
	case err != nil:
		return err
	case !s.canStock(ctx, by, curSeller):
		return fmt.Errorf("%w: that ID is taken", ErrInvalid)
	}
	for _, t := range p.Inbounds {
		var x int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM inbounds WHERE tag=?`, t).Scan(&x); err != nil {
			return fmt.Errorf("%w: unknown inbound %q", ErrInvalid, t)
		}
	}
	if p.Seller != "" {
		p.PriceStars = 0 // Stars go to the owner's bot only
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO products(rowid,id,seller,name,plan,gb,days,max_ips,inbounds,price,status,first_use,created_unix,price_stars,category,no_renew,per_buyer,sort)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET seller=excluded.seller, name=excluded.name, plan=excluded.plan,
gb=excluded.gb, days=excluded.days, max_ips=excluded.max_ips, inbounds=excluded.inbounds, price=excluded.price,
status=excluded.status, first_use=excluded.first_use, price_stars=excluded.price_stars, category=excluded.category,
no_renew=excluded.no_renew, per_buyer=excluded.per_buyer, sort=excluded.sort`,
		rowid, p.ID, p.Seller, p.Name, p.Plan, p.GB, p.Days, p.MaxIPs, strings.Join(p.Inbounds, ","), p.Price, p.Status, p.FirstUse, s.now().Unix(), p.PriceStars,
		p.Category, p.NoRenew, p.PerBuyer, p.Sort)
	if err != nil {
		return err
	}
	return tx.Commit()
}

const productCols = `id,seller,name,plan,gb,days,max_ips,inbounds,price,status,first_use,price_stars,category,no_renew,per_buyer,sort`

func scanProduct(row scanner) (Product, error) {
	var p Product
	var tags string
	err := row.Scan(&p.ID, &p.Seller, &p.Name, &p.Plan, &p.GB, &p.Days, &p.MaxIPs, &tags, &p.Price, &p.Status, &p.FirstUse, &p.PriceStars, &p.Category, &p.NoRenew, &p.PerBuyer, &p.Sort)
	p.Inbounds = splitTags(tags)
	return p, err
}

// Products lists what by may see: owners everything, a representative its
// own products. publishedOnly is for storefronts (bots).
func (s *Store) Products(ctx context.Context, by Principal, publishedOnly bool) ([]Product, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT `+productCols+` FROM products
WHERE (?='owner' OR seller=? OR seller IN (SELECT id FROM reps WHERE parent_id=? AND parent_id<>'')) AND (?=0 OR status='published') ORDER BY seller,sort,price,id`, by.Role, by.RepID, by.RepID, publishedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, err
		}
		if by.Role != "owner" && p.Seller == "" {
			continue
		}
		if isCustomProduct(p.ID) {
			continue // a customer's own size (customplan.go): never in a list
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreateOrder records a request for a published product. clientEmail empty
// means a new client; otherwise it renews that client, which must belong to
// the product's seller.
func (s *Store) CreateOrder(ctx context.Context, by Principal, productID, buyer, clientEmail, note string) (int64, error) {
	return s.createOrder(ctx, by, productID, buyer, clientEmail, note, clientEmail != "")
}

// CreateOrderNamed orders a new client under a name the seller chose. The
// name must be free; if it is taken by the time the order is delivered, the
// order number is added to it.
func (s *Store) CreateOrderNamed(ctx context.Context, by Principal, productID, buyer, name, note string) (int64, error) {
	if !emailRE.MatchString(name) {
		return 0, fmt.Errorf("%w: the name may use only English letters, digits and . _ - @ +", ErrInvalid)
	}
	var n int
	if err := s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM clients WHERE email=? COLLATE NOCASE`, name).Scan(&n); err != nil {
		return 0, err
	}
	if n != 0 {
		return 0, fmt.Errorf("%w: client already exists", ErrInvalid)
	}
	return s.createOrder(ctx, by, productID, buyer, name, note, false)
}

func (s *Store) createOrder(ctx context.Context, by Principal, productID, buyer, clientEmail, note string, renew bool) (int64, error) {
	p, err := scanProduct(s.ro.QueryRowContext(ctx, `SELECT `+productCols+` FROM products WHERE id=?`, productID))
	if err != nil {
		return 0, ErrNotFound
	}
	if !canSell(by, p.Seller) {
		return 0, ErrNotFound
	}
	if p.Status != "published" {
		return 0, fmt.Errorf("%w: product is not published", ErrInvalid)
	}
	if len(buyer) > 200 || len(note) > 1000 {
		return 0, ErrInvalid
	}
	if renew && p.NoRenew {
		return 0, fmt.Errorf("%w: this product is for new services only", ErrInvalid)
	}
	if !renew && p.PerBuyer > 0 && buyer != "" {
		var n int
		_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE product_id=? AND buyer=? AND renew=0 AND status IN ('pending','fulfilled')`, p.ID, buyer).Scan(&n)
		if n >= p.PerBuyer {
			return 0, fmt.Errorf("%w: you have reached the purchase limit for this product", ErrInvalid)
		}
	}
	if renew {
		var owner string
		if err := s.ro.QueryRowContext(ctx, `SELECT rep_id FROM clients WHERE email=?`, clientEmail).Scan(&owner); err != nil || owner != p.Seller {
			return 0, fmt.Errorf("%w: unknown client for this seller", ErrInvalid)
		}
	}
	r, err := s.db.ExecContext(ctx, `INSERT INTO orders(product_id,seller,buyer,client_email,renew,amount,note,created_unix) VALUES(?,?,?,?,?,?,?,?)`,
		p.ID, p.Seller, buyer, clientEmail, renew, p.Price, note, s.now().Unix())
	if err != nil {
		return 0, err
	}
	id, err := r.LastInsertId()
	if err == nil && buyer != "" {
		s.applyHeldDiscount(ctx, id, buyer, p.ID, p.Price)
	}
	return id, err
}

// Orders lists orders newest first within by's scope.
func (s *Store) Orders(ctx context.Context, by Principal, status string, limit int) ([]Order, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT o.id,o.product_id,COALESCE(p.name,''),o.seller,o.buyer,o.client_email,o.renew,o.amount,o.status,o.note,
o.created_unix,o.done_unix,o.done_by,o.method,o.stars,o.discount_code,o.discount,o.receipt,o.receipt_unix FROM orders o LEFT JOIN products p ON p.id=o.product_id
WHERE (?='owner' OR (o.seller=? AND o.seller<>'')) AND (?='' OR o.status=?) ORDER BY o.id DESC LIMIT ?`, by.Role, by.RepID, status, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		var o Order
		if err := rows.Scan(&o.ID, &o.ProductID, &o.ProductName, &o.Seller, &o.Buyer, &o.ClientEmail, &o.Renew, &o.Amount, &o.Status, &o.Note,
			&o.CreatedUnix, &o.DoneUnix, &o.DoneBy, &o.Method, &o.Stars, &o.DiscountCode, &o.Discount, &o.Receipt, &o.ReceiptUnix); err != nil {
			return nil, err
		}
		o.HasReceipt = o.Receipt != ""
		out = append(out, o)
	}
	return out, rows.Err()
}

// FulfillOrder turns a pending order into a client (or a renewal) and marks
// it fulfilled. For a representative's order the client is charged to that
// representative's credit; insufficient credit leaves the order pending.
func (s *Store) FulfillOrder(ctx context.Context, by Principal, id int64) (string, error) {
	var o Order
	err := s.ro.QueryRowContext(ctx, `SELECT product_id,seller,buyer,client_email,renew,status FROM orders WHERE id=?`, id).
		Scan(&o.ProductID, &o.Seller, &o.Buyer, &o.ClientEmail, &o.Renew, &o.Status)
	if err != nil || !canSell(by, o.Seller) {
		return "", ErrNotFound
	}
	if o.Status != "pending" {
		return "", fmt.Errorf("%w: order is %s", ErrInvalid, o.Status)
	}
	p, err := scanProduct(s.ro.QueryRowContext(ctx, `SELECT `+productCols+` FROM products WHERE id=?`, o.ProductID))
	if err != nil {
		return "", fmt.Errorf("%w: product is gone", ErrInvalid)
	}
	now := s.now().Unix()
	var c Client
	email := o.ClientEmail
	if o.Renew {
		// A renewal starts a new period (see renew.go), charged to the seller.
		if _, err := s.renewPeriod(ctx, by.User, o.Seller, email, p.Plan, p.GB<<30, p.Days, p.FirstUse); err != nil {
			return "", err
		}
	} else {
		if email == "" {
			email = fmt.Sprintf("%s-%d", p.ID, id)
		} else {
			// A chosen name that got taken meanwhile must never overwrite that client.
			var n int
			_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM clients WHERE email=? COLLATE NOCASE`, email).Scan(&n)
			if n != 0 {
				email = fmt.Sprintf("%s-%d", email, id)
			}
		}
		ibs := p.Inbounds
		if len(ibs) == 0 {
			ibs = s.SellerInbounds(ctx, o.Seller) // none picked = every inbound, also ones added later
		}
		c = Client{Email: email, Enabled: true, MaxIPs: p.MaxIPs, Inbounds: ibs, VolumeBytes: -1}
		if p.Plan == "volume" {
			c.VolumeBytes = p.GB << 30
		}
		if p.FirstUse {
			c.DurationSeconds = p.Days * 86400
		} else {
			c.ExpiresUnix = now + p.Days*86400
		}
	}
	actor := by.User
	if !o.Renew {
		if o.Seller != "" {
			err = s.RepPutClient(ctx, actor, o.Seller, c, p.Plan)
		} else {
			err = s.PutClient(ctx, c)
		}
		if err != nil {
			return "", err
		}
	}
	r, err := s.db.ExecContext(ctx, `UPDATE orders SET status='fulfilled', client_email=?, done_unix=?, done_by=? WHERE id=? AND status='pending'`, email, now, actor, id)
	if err != nil {
		return "", err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return "", fmt.Errorf("%w: order changed meanwhile", ErrInvalid)
	}
	tell := noticesFor(o.Seller) // the bot of the shop the order was made in
	if o.Seller == "" {
		if referrer, reward := s.rewardReferral(ctx, id); reward > 0 && tell.reward != nil {
			tell.reward(referrer, reward, 0)
		} else if referrer, toman := s.rewardReferralToman(ctx, id); toman > 0 && tell.reward != nil {
			tell.reward(referrer, 0, toman)
		}
		if referrer, bytes, to := s.rewardReferralBonus(ctx, id); bytes > 0 && tell.bonus != nil {
			tell.bonus(referrer, bytes, to)
		}
	} else if _, referrer, toman, bytes, to := s.rewardRepReferral(ctx, id); referrer != 0 {
		if toman > 0 && tell.reward != nil {
			tell.reward(referrer, 0, toman)
		}
		if bytes > 0 && tell.bonus != nil {
			tell.bonus(referrer, bytes, to)
		}
	}
	if email != "" {
		if chat, ok := TgChatOfBuyer(o.Buyer); ok {
			var bytes int64
			if o.Seller == "" {
				bytes = s.applyPendingRefBonus(ctx, chat, email)
			} else {
				bytes = s.applyPendingRepBonus(ctx, o.Seller, chat, email)
			}
			if bytes > 0 && tell.bonus != nil {
				tell.bonus(chat, bytes, email)
			}
		}
	}
	return email, nil
}

// SetRewardHook registers the main bot's referral notification (Stars or
// toman, whichever the order was paid in); see SetReferralNotices.
func SetRewardHook(f func(referrer, stars, toman int64)) {
	n := noticesFor("")
	SetReferralNotices("", f, n.bonus)
}

// CancelOrder closes a pending order without touching any client or credit.
func (s *Store) CancelOrder(ctx context.Context, by Principal, id int64) error {
	var seller string
	if err := s.ro.QueryRowContext(ctx, `SELECT seller FROM orders WHERE id=?`, id).Scan(&seller); err != nil || !canSell(by, seller) {
		return ErrNotFound
	}
	r, err := s.db.ExecContext(ctx, `UPDATE orders SET status='cancelled', done_unix=?, done_by=? WHERE id=? AND status='pending'`, s.now().Unix(), by.User, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return fmt.Errorf("%w: only pending orders can be cancelled", ErrInvalid)
	}
	s.releaseDiscount(ctx, id)
	s.markCardUse(ctx, OrderRef(id), "void")
	return nil
}

func (s *Store) clientInbounds(ctx context.Context, email string) ([]string, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT tag FROM client_inbounds WHERE email=? ORDER BY tag`, email)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetManageProducts grants or revokes a representative's product management.
func (s *Store) SetManageProducts(ctx context.Context, repID string, on bool) error {
	r, err := s.db.ExecContext(ctx, `UPDATE reps SET manage_products=? WHERE id=?`, on, repID)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// canManageProducts: owners always; a representative with the grant.
func (s *Store) canManageProducts(ctx context.Context, by Principal) error {
	if by.Role == "owner" {
		return nil
	}
	if by.Role == "rep" && s.IsSubSeller(ctx, by.RepID) {
		// Its reseller decides (subplans.go).
		if !s.subMayPlan(ctx, by.RepID) {
			return fmt.Errorf("%w: your reseller sets your plans", ErrPolicy)
		}
		return nil
	}
	var manage bool
	if by.Role != "rep" || s.ro.QueryRowContext(ctx, `SELECT manage_products FROM reps WHERE id=?`, by.RepID).Scan(&manage) != nil || !manage {
		return fmt.Errorf("%w: managing products is not allowed", ErrPolicy)
	}
	return nil
}

// childOf reports whether seller is a sub-seller of rep.
func (s *Store) childOf(ctx context.Context, seller, rep string) bool {
	var parent string
	return seller != "" && rep != "" && s.ro.QueryRowContext(ctx, `SELECT parent_id FROM reps WHERE id=?`, seller).Scan(&parent) == nil && parent == rep
}

// canStock: may by see and edit the products of seller — the owner all,
// a reseller its own and its sub-sellers', a sub-seller (read only) its own.
func (s *Store) canStock(ctx context.Context, by Principal, seller string) bool {
	return canSell(by, seller) || (by.Role == "rep" && s.childOf(ctx, seller, by.RepID))
}

// repMayStock: a reseller makes products for itself or for its own
// sub-sellers; a sub-seller makes none.
func (s *Store) repMayStock(ctx context.Context, by Principal, seller string) error {
	if s.IsSubSeller(ctx, by.RepID) {
		// Its own plans only, when its reseller lets it (subplans.go).
		if seller != by.RepID || !s.subMayPlan(ctx, by.RepID) {
			return fmt.Errorf("%w: your reseller sets your plans", ErrPolicy)
		}
		return nil
	}
	if seller != by.RepID && !s.childOf(ctx, seller, by.RepID) {
		return fmt.Errorf("%w: unknown seller", ErrInvalid)
	}
	return nil
}

// subSellerPlan: a sub-seller sells only a plan its reseller defined for
// it (a published product with the same type, volume, term and users).
func (s *Store) subSellerPlan(ctx context.Context, repID, plan string, volBytes, days int64, ips int, renew bool) error {
	if !s.IsSubSeller(ctx, repID) {
		return nil
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT `+productCols+` FROM products WHERE seller=? AND status='published'`, repID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return err
		}
		if p.Plan == plan && (plan == "unlimited" || p.GB<<30 == volBytes) && p.Days == days && (ips < 0 || p.MaxIPs == ips) && !(renew && p.NoRenew) {
			return nil
		}
	}
	return fmt.Errorf("%w: sub-sellers sell only the plans their reseller defined", ErrPolicy)
}

// SellerInbounds: the inbounds a seller's products give when none are
// picked: the representative's allowed list, or every customer inbound.
func (s *Store) SellerInbounds(ctx context.Context, seller string) []string {
	if seller != "" {
		if pol, err := s.RepPolicyOf(ctx, seller); err == nil && len(pol.Inbounds) > 0 {
			return pol.Inbounds
		}
	}
	list, _ := s.Inbounds(ctx)
	out := []string{}
	for _, ib := range list {
		switch ib.Protocol {
		case "socks", "http", "dokodemo-door", "tunnel", "mtproto":
			continue
		}
		if ib.Enabled {
			out = append(out, ib.Tag)
		}
	}
	return out
}

// ProductByID returns one product by may manage or sell.
func (s *Store) ProductByID(ctx context.Context, by Principal, id string) (Product, error) {
	p, err := scanProduct(s.ro.QueryRowContext(ctx, `SELECT `+productCols+` FROM products WHERE id=?`, id))
	if err != nil || !s.canStock(ctx, by, p.Seller) || (by.Role != "owner" && p.Seller == "") {
		return Product{}, ErrNotFound
	}
	return p, nil
}

// DeleteProduct removes a product that was never ordered; one with orders
// is archived instead (hidden, restorable) so the order history keeps its
// name. It reports whether the row was really removed.
func (s *Store) DeleteProduct(ctx context.Context, by Principal, id string) (bool, error) {
	p, err := s.ProductByID(ctx, by, id)
	if err != nil {
		return false, err
	}
	if p.Seller != "" || by.Role != "owner" {
		if err := s.canManageProducts(ctx, by); err != nil {
			return false, err
		}
		if err := s.repMayStock(ctx, by, p.Seller); by.Role == "rep" && err != nil {
			return false, err
		}
	}
	var n int
	if err := s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE product_id=?`, id).Scan(&n); err != nil {
		return false, err
	}
	if n == 0 {
		_, err = s.db.ExecContext(ctx, `DELETE FROM products WHERE id=?`, id)
		return err == nil, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE products SET status='archived' WHERE id=?`, id)
	return false, err
}

// ReorderProducts sets the shop order of a seller's products in one go.
func (s *Store) ReorderProducts(ctx context.Context, by Principal, seller string, ids []string) error {
	if by.Role == "rep" {
		if seller == "" {
			seller = by.RepID
		}
		if err := s.repMayStock(ctx, by, seller); err != nil {
			return err
		}
	}
	if err := s.canManageProducts(ctx, by); err != nil {
		return err
	}
	if len(ids) > 1000 {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE products SET sort=? WHERE id=? AND seller=?`, (i+1)*10, id, seller); err != nil {
			return err
		}
	}
	return tx.Commit()
}
