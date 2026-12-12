// Package catalog manages service categories, service listings, listing images
// and customer favourites. Public search lives in the search package.
package catalog

import (
	"context"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/cache"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/storage"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
	"github.com/Arman9444/ServiceSphere/internal/provider"
	"github.com/Arman9444/ServiceSphere/internal/user"
)

type Category struct {
	ID           uuid.UUID  `json:"id"`
	ParentID     *uuid.UUID `json:"parent_id"`
	Slug         string     `json:"slug"`
	Name         string     `json:"name"`
	NameBN       string     `json:"name_bn"`
	Description  string     `json:"description"`
	Icon         string     `json:"icon"`
	Keywords     []string   `json:"keywords"`
	SortOrder    int        `json:"sort_order"`
	IsActive     bool       `json:"is_active"`
	ServiceCount int        `json:"service_count"`
}

type Image struct {
	ID      uuid.UUID `json:"id"`
	URL     string    `json:"url"`
	AltText string    `json:"alt_text"`
}

type Listing struct {
	ID               uuid.UUID `json:"id"`
	ProviderID       uuid.UUID `json:"provider_id"`
	ProviderName     string    `json:"provider_name"`
	ProviderSlug     string    `json:"provider_slug"`
	ProviderRating   float64   `json:"provider_rating"`
	ProviderVerified bool      `json:"provider_verified"`
	ProviderTimezone string    `json:"provider_timezone"`
	CategoryID       uuid.UUID `json:"category_id"`
	CategoryName     string    `json:"category_name"`
	CategorySlug     string    `json:"category_slug"`
	Title            string    `json:"title"`
	Slug             string    `json:"slug"`
	Description      string    `json:"description"`
	PriceCents       int64     `json:"price_cents"`
	PriceType        string    `json:"price_type"`
	Currency         string    `json:"currency"`
	DurationMinutes  int       `json:"duration_minutes"`
	LocationType     string    `json:"location_type"`
	City             string    `json:"city"`
	Tags             []string  `json:"tags"`
	Status           string    `json:"status"`
	ModerationNote   *string   `json:"moderation_note,omitempty"`
	SEOTitle         string    `json:"seo_title"`
	SEODescription   string    `json:"seo_description"`
	RatingAvg        float64   `json:"rating_avg"`
	RatingCount      int       `json:"rating_count"`
	BookingCount     int       `json:"booking_count"`
	Images           []Image   `json:"images"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// ListingSelect is shared with the search and recommendation packages.
const ListingSelect = `
	SELECT s.id, s.provider_id, p.business_name, p.slug, p.rating_avg::float8, p.verification_status = 'approved', p.timezone,
	       s.category_id, c.name, c.slug, s.title, s.slug, s.description, s.price_cents, s.price_type, s.currency,
	       s.duration_minutes, s.location_type, s.city, s.tags, s.status, s.moderation_note, s.seo_title, s.seo_description,
	       s.rating_avg::float8, s.rating_count, s.booking_count,
	       coalesce((SELECT json_agg(json_build_object('id', i.id, 'url', i.url, 'alt_text', i.alt_text) ORDER BY i.sort_order, i.created_at)
	                 FROM service_images i WHERE i.service_id = s.id), '[]'),
	       s.created_at, s.updated_at
	FROM services s
	JOIN provider_profiles p ON p.id = s.provider_id
	JOIN service_categories c ON c.id = s.category_id `

// PublicVisible is the SQL condition for listings customers may see.
const PublicVisible = ` s.status = 'active' AND s.deleted_at IS NULL AND p.verification_status = 'approved' `

func ScanListing(row pgx.Row) (*Listing, error) {
	var l Listing
	err := row.Scan(&l.ID, &l.ProviderID, &l.ProviderName, &l.ProviderSlug, &l.ProviderRating, &l.ProviderVerified, &l.ProviderTimezone,
		&l.CategoryID, &l.CategoryName, &l.CategorySlug, &l.Title, &l.Slug, &l.Description, &l.PriceCents, &l.PriceType, &l.Currency,
		&l.DurationMinutes, &l.LocationType, &l.City, &l.Tags, &l.Status, &l.ModerationNote, &l.SEOTitle, &l.SEODescription,
		&l.RatingAvg, &l.RatingCount, &l.BookingCount, &l.Images, &l.CreatedAt, &l.UpdatedAt)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("service")
	}
	return &l, err
}

// CollectListings scans all rows into listings.
func CollectListings(rows pgx.Rows) ([]Listing, error) {
	defer rows.Close()
	out := []Listing{}
	for rows.Next() {
		l, err := ScanListing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

type Service struct {
	pool    *pgxpool.Pool
	cache   cache.Cache
	storage *storage.Local
}

func NewService(pool *pgxpool.Pool, c cache.Cache, st *storage.Local) *Service {
	return &Service{pool: pool, cache: c, storage: st}
}

// ---------- categories ----------

const categoriesCacheKey = "catalog:categories:v1"

func (s *Service) Categories(ctx context.Context) ([]Category, error) {
	return cache.GetJSON(ctx, s.cache, categoriesCacheKey, 10*time.Minute, func(ctx context.Context) ([]Category, error) {
		rows, err := s.pool.Query(ctx, `
			SELECT c.id, c.parent_id, c.slug, c.name, c.name_bn, c.description, c.icon, c.keywords, c.sort_order, c.is_active,
			       (SELECT count(*) FROM services s JOIN provider_profiles p ON p.id = s.provider_id
			        WHERE s.category_id = c.id AND `+PublicVisible+`)
			FROM service_categories c WHERE c.is_active ORDER BY c.sort_order, c.name`)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Category, error) {
			var c Category
			err := r.Scan(&c.ID, &c.ParentID, &c.Slug, &c.Name, &c.NameBN, &c.Description, &c.Icon, &c.Keywords, &c.SortOrder, &c.IsActive, &c.ServiceCount)
			return c, err
		})
	})
}

// AdminCategories lists every category, inactive ones included, uncached.
func (s *Service) AdminCategories(ctx context.Context) ([]Category, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.parent_id, c.slug, c.name, c.name_bn, c.description, c.icon, c.keywords, c.sort_order, c.is_active,
		       (SELECT count(*) FROM services s WHERE s.category_id = c.id)
		FROM service_categories c ORDER BY c.is_active DESC, c.sort_order, c.name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Category, error) {
		var c Category
		err := r.Scan(&c.ID, &c.ParentID, &c.Slug, &c.Name, &c.NameBN, &c.Description, &c.Icon, &c.Keywords, &c.SortOrder, &c.IsActive, &c.ServiceCount)
		return c, err
	})
}

type CategoryInput struct {
	ParentID    *uuid.UUID `json:"parent_id"`
	Slug        string     `json:"slug"`
	Name        string     `json:"name"`
	NameBN      string     `json:"name_bn"`
	Description string     `json:"description"`
	Icon        string     `json:"icon"`
	Keywords    []string   `json:"keywords"`
	SortOrder   int        `json:"sort_order"`
	IsActive    *bool      `json:"is_active"`
}

func (in *CategoryInput) validate() error {
	v := validate.New()
	v.Slug("slug", in.Slug)
	v.Len("name", in.Name, 2, 80)
	v.MaxLen("description", in.Description, 500)
	v.Check(len(in.Keywords) <= 40, "keywords", "at most 40 keywords")
	if in.Icon == "" {
		in.Icon = "wrench"
	}
	if in.Keywords == nil {
		in.Keywords = []string{}
	}
	return v.Err()
}

func (s *Service) CreateCategory(ctx context.Context, admin auth.Principal, in CategoryInput) (*Category, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	active := in.IsActive == nil || *in.IsActive
	var c Category
	err := s.pool.QueryRow(ctx, `INSERT INTO service_categories (parent_id, slug, name, name_bn, description, icon, keywords, sort_order, is_active)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, in.ParentID, in.Slug, in.Name, in.NameBN, in.Description, in.Icon, in.Keywords, in.SortOrder, active).Scan(&c.ID)
	if database.IsUniqueViolation(err) {
		return nil, apperr.Conflict("slug_taken", "A category with this slug already exists.")
	}
	if err != nil {
		return nil, err
	}
	_ = s.cache.Delete(ctx, categoriesCacheKey)
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "category.created", EntityType: "category", EntityID: c.ID.String()})
	c.ParentID, c.Slug, c.Name, c.NameBN, c.Description, c.Icon, c.Keywords, c.SortOrder, c.IsActive = in.ParentID, in.Slug, in.Name, in.NameBN, in.Description, in.Icon, in.Keywords, in.SortOrder, active
	return &c, nil
}

func (s *Service) UpdateCategory(ctx context.Context, admin auth.Principal, id uuid.UUID, in CategoryInput) error {
	if err := in.validate(); err != nil {
		return err
	}
	if in.ParentID != nil && *in.ParentID == id {
		return apperr.Validation(map[string]string{"parent_id": "cannot be the category itself"})
	}
	active := in.IsActive == nil || *in.IsActive
	tag, err := s.pool.Exec(ctx, `UPDATE service_categories SET parent_id=$2, slug=$3, name=$4, name_bn=$5, description=$6, icon=$7,
		keywords=$8, sort_order=$9, is_active=$10 WHERE id=$1`, id, in.ParentID, in.Slug, in.Name, in.NameBN, in.Description, in.Icon, in.Keywords, in.SortOrder, active)
	if database.IsUniqueViolation(err) {
		return apperr.Conflict("slug_taken", "A category with this slug already exists.")
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("category")
	}
	_ = s.cache.Delete(ctx, categoriesCacheKey)
	return audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "category.updated", EntityType: "category", EntityID: id.String()})
}

func (s *Service) DeleteCategory(ctx context.Context, admin auth.Principal, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM service_categories WHERE id = $1`, id)
	if database.IsForeignKeyViolation(err) {
		return apperr.Conflict("category_in_use", "This category has services or sub-categories. Deactivate it instead.")
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("category")
	}
	_ = s.cache.Delete(ctx, categoriesCacheKey)
	return audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "category.deleted", EntityType: "category", EntityID: id.String()})
}

// ---------- listings ----------

// Get returns a listing. Non-public listings are visible only to their owner and admins.
func (s *Service) Get(ctx context.Context, viewer *auth.Principal, idOrSlug string) (*Listing, error) {
	var l *Listing
	var err error
	if id, perr := uuid.Parse(idOrSlug); perr == nil {
		l, err = ScanListing(s.pool.QueryRow(ctx, ListingSelect+`WHERE s.id = $1 AND s.deleted_at IS NULL`, id))
	} else {
		l, err = ScanListing(s.pool.QueryRow(ctx, ListingSelect+`WHERE s.slug = $1 AND s.deleted_at IS NULL`, idOrSlug))
	}
	if err != nil {
		return nil, err
	}
	if l.Status != "active" || !l.ProviderVerified {
		if viewer == nil || !(viewer.IsAdmin() || s.ownsProvider(ctx, viewer.UserID, l.ProviderID)) {
			return nil, apperr.NotFound("service")
		}
	}
	return l, nil
}

func (s *Service) ownsProvider(ctx context.Context, userID, providerID uuid.UUID) bool {
	pid, err := provider.IDForUser(ctx, s.pool, userID)
	return err == nil && pid == providerID
}

type ListingInput struct {
	CategoryID      *uuid.UUID `json:"category_id"`
	Title           *string    `json:"title"`
	Description     *string    `json:"description"`
	PriceCents      *int64     `json:"price_cents"`
	PriceType       *string    `json:"price_type"`
	DurationMinutes *int       `json:"duration_minutes"`
	LocationType    *string    `json:"location_type"`
	City            *string    `json:"city"`
	Tags            *[]string  `json:"tags"`
	Status          *string    `json:"status"`
	SEOTitle        *string    `json:"seo_title"`
	SEODescription  *string    `json:"seo_description"`
}

func (in *ListingInput) validate(create bool) error {
	v := validate.New()
	if create {
		v.Check(in.CategoryID != nil, "category_id", "is required")
		v.Check(in.Title != nil, "title", "is required")
		v.Check(in.PriceCents != nil, "price_cents", "is required")
		v.Check(in.DurationMinutes != nil, "duration_minutes", "is required")
	}
	if in.Title != nil {
		*in.Title = strings.TrimSpace(*in.Title)
		v.Len("title", *in.Title, 3, 140)
	}
	if in.Description != nil {
		v.MaxLen("description", *in.Description, 5000)
	}
	if in.PriceCents != nil {
		v.Range("price_cents", *in.PriceCents, 0, 100_000_000)
	}
	if in.PriceType != nil {
		v.OneOf("price_type", *in.PriceType, "fixed", "starting_at", "hourly")
	}
	if in.DurationMinutes != nil {
		v.Range("duration_minutes", int64(*in.DurationMinutes), 15, 720)
		v.Check(*in.DurationMinutes%15 == 0, "duration_minutes", "must be a multiple of 15")
	}
	if in.LocationType != nil {
		v.OneOf("location_type", *in.LocationType, "on_site", "in_store", "remote")
	}
	if in.City != nil {
		v.MaxLen("city", *in.City, 80)
	}
	if in.Tags != nil {
		v.Check(len(*in.Tags) <= 15, "tags", "at most 15 tags")
		clean := make([]string, 0, len(*in.Tags))
		for _, t := range *in.Tags {
			t = strings.ToLower(strings.TrimSpace(t))
			if t != "" && len(t) <= 40 && !slices.Contains(clean, t) {
				clean = append(clean, t)
			}
		}
		*in.Tags = clean
	}
	if in.Status != nil {
		v.OneOf("status", *in.Status, "draft", "active", "paused") // "suspended" is admin-only
	}
	if in.SEOTitle != nil {
		v.MaxLen("seo_title", *in.SEOTitle, 70)
	}
	if in.SEODescription != nil {
		v.MaxLen("seo_description", *in.SEODescription, 170)
	}
	return v.Err()
}

func (s *Service) Create(ctx context.Context, p auth.Principal, in ListingInput) (*Listing, error) {
	if err := in.validate(true); err != nil {
		return nil, err
	}
	pid, err := provider.IDForUser(ctx, s.pool, p.UserID)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	err = database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO services (provider_id, category_id, title, slug, description, price_cents, price_type, duration_minutes,
			                      location_type, city, tags, status, seo_title, seo_description)
			VALUES ($1, $2, $3, $4, coalesce($5, ''), $6, coalesce($7, 'fixed'), $8, coalesce($9, 'on_site'),
			        coalesce($10, (SELECT city FROM provider_profiles WHERE id = $1)), coalesce($11::text[], '{}'), coalesce($12, 'draft'),
			        coalesce($13, ''), coalesce($14, ''))
			RETURNING id`,
			pid, in.CategoryID, in.Title, user.UniqueSlug(*in.Title), in.Description, in.PriceCents, in.PriceType, in.DurationMinutes,
			in.LocationType, in.City, in.Tags, in.Status, in.SEOTitle, in.SEODescription).Scan(&id)
		if database.IsForeignKeyViolation(err) {
			return apperr.Validation(map[string]string{"category_id": "does not exist"})
		}
		if err != nil {
			return err
		}
		return events.Publish(ctx, tx, events.Event{Type: events.ServiceChanged, AggregateType: "service", AggregateID: id.String(),
			Payload: map[string]any{"service_id": id}})
	})
	if err != nil {
		return nil, err
	}
	_ = s.cache.Delete(ctx, categoriesCacheKey)
	return s.Get(ctx, &p, id.String())
}

func (s *Service) Update(ctx context.Context, p auth.Principal, id uuid.UUID, in ListingInput) (*Listing, error) {
	if err := in.validate(false); err != nil {
		return nil, err
	}
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `SELECT s.status FROM services s JOIN provider_profiles p ON p.id = s.provider_id
			WHERE s.id = $1 AND p.user_id = $2 AND s.deleted_at IS NULL FOR UPDATE OF s`, id, p.UserID).Scan(&status)
		if database.IsNoRows(err) {
			return apperr.NotFound("service")
		}
		if err != nil {
			return err
		}
		if status == "suspended" && in.Status != nil {
			return apperr.Forbidden("This listing was suspended by moderators. Contact support to restore it.")
		}
		_, err = tx.Exec(ctx, `UPDATE services SET category_id = coalesce($2, category_id), title = coalesce($3, title),
			description = coalesce($4, description), price_cents = coalesce($5, price_cents), price_type = coalesce($6, price_type),
			duration_minutes = coalesce($7, duration_minutes), location_type = coalesce($8, location_type), city = coalesce($9, city),
			tags = coalesce($10, tags), status = coalesce($11, status), seo_title = coalesce($12, seo_title),
			seo_description = coalesce($13, seo_description) WHERE id = $1`,
			id, in.CategoryID, in.Title, in.Description, in.PriceCents, in.PriceType, in.DurationMinutes, in.LocationType, in.City,
			in.Tags, in.Status, in.SEOTitle, in.SEODescription)
		if database.IsForeignKeyViolation(err) {
			return apperr.Validation(map[string]string{"category_id": "does not exist"})
		}
		if err != nil {
			return err
		}
		return events.Publish(ctx, tx, events.Event{Type: events.ServiceChanged, AggregateType: "service", AggregateID: id.String(),
			Payload: map[string]any{"service_id": id}})
	})
	if err != nil {
		return nil, err
	}
	_ = s.cache.Delete(ctx, categoriesCacheKey)
	return s.Get(ctx, &p, id.String())
}

// Delete soft-deletes a listing (bookings and reviews keep referencing it).
func (s *Service) Delete(ctx context.Context, p auth.Principal, id uuid.UUID) error {
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE services SET deleted_at = now(), status = 'paused'
			WHERE id = $1 AND deleted_at IS NULL AND provider_id = (SELECT id FROM provider_profiles WHERE user_id = $2)`, id, p.UserID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound("service")
		}
		_, _ = tx.Exec(ctx, `DELETE FROM embeddings WHERE entity_type = 'service' AND entity_id = $1`, id)
		_ = s.cache.Delete(ctx, categoriesCacheKey)
		return nil
	})
}

func (s *Service) Mine(ctx context.Context, p auth.Principal) ([]Listing, error) {
	rows, err := s.pool.Query(ctx, ListingSelect+`WHERE p.user_id = $1 AND s.deleted_at IS NULL ORDER BY s.created_at DESC`, p.UserID)
	if err != nil {
		return nil, err
	}
	return CollectListings(rows)
}

const MaxImageBytes = 5 << 20

func (s *Service) AddImage(ctx context.Context, p auth.Principal, serviceID uuid.UUID, alt string, r io.Reader) (*Image, error) {
	if !s.ownsService(ctx, p.UserID, serviceID) {
		return nil, apperr.NotFound("service")
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM service_images WHERE service_id = $1`, serviceID).Scan(&count); err != nil {
		return nil, err
	}
	if count >= 8 {
		return nil, apperr.Conflict("too_many_images", "A listing can have at most 8 images.")
	}
	saved, err := s.storage.Save(storage.Public, r, MaxImageBytes, "image/jpeg", "image/png", "image/webp")
	if err != nil {
		return nil, err
	}
	if len(alt) > 200 {
		alt = alt[:200]
	}
	img := Image{URL: saved.URL, AltText: alt}
	err = s.pool.QueryRow(ctx, `INSERT INTO service_images (service_id, file_key, url, alt_text, sort_order) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		serviceID, saved.Key, saved.URL, alt, count).Scan(&img.ID)
	if err != nil {
		_ = s.storage.Delete(storage.Public, saved.Key)
		return nil, err
	}
	return &img, nil
}

func (s *Service) DeleteImage(ctx context.Context, p auth.Principal, serviceID, imageID uuid.UUID) error {
	if !s.ownsService(ctx, p.UserID, serviceID) {
		return apperr.NotFound("service")
	}
	var key string
	err := s.pool.QueryRow(ctx, `DELETE FROM service_images WHERE id = $1 AND service_id = $2 RETURNING file_key`, imageID, serviceID).Scan(&key)
	if database.IsNoRows(err) {
		return apperr.NotFound("image")
	}
	if err != nil {
		return err
	}
	return s.storage.Delete(storage.Public, key)
}

func (s *Service) ownsService(ctx context.Context, userID, serviceID uuid.UUID) bool {
	var ok bool
	_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM services s JOIN provider_profiles p ON p.id = s.provider_id
		WHERE s.id = $1 AND p.user_id = $2 AND s.deleted_at IS NULL)`, serviceID, userID).Scan(&ok)
	return ok
}

// ---------- moderation ----------

func (s *Service) AdminList(ctx context.Context, q, status string, pg httpx.Pagination) ([]Listing, int64, error) {
	where := `WHERE s.deleted_at IS NULL AND ($1 = '' OR s.title ILIKE '%' || $1 || '%' OR p.business_name ILIKE '%' || $1 || '%')
		AND ($2 = '' OR s.status = $2)`
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM services s JOIN provider_profiles p ON p.id = s.provider_id `+where, q, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, ListingSelect+where+` ORDER BY s.updated_at DESC, s.id LIMIT $3 OFFSET $4`, q, status, pg.Limit(), pg.Offset())
	if err != nil {
		return nil, 0, err
	}
	list, err := CollectListings(rows)
	return list, total, err
}

func (s *Service) Moderate(ctx context.Context, admin auth.Principal, id uuid.UUID, status, note string) error {
	v := validate.New()
	v.OneOf("status", status, "active", "suspended", "paused")
	if status == "suspended" {
		v.Len("note", note, 5, 1000)
	}
	if err := v.Err(); err != nil {
		return err
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE services SET status = $2, moderation_note = nullif($3, '') WHERE id = $1 AND deleted_at IS NULL`, id, status, note)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound("service")
		}
		if err := events.Publish(ctx, tx, events.Event{Type: events.ServiceChanged, AggregateType: "service", AggregateID: id.String(),
			Payload: map[string]any{"service_id": id, "moderated": status}}); err != nil {
			return err
		}
		_ = s.cache.Delete(ctx, categoriesCacheKey)
		return audit.Write(ctx, tx, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "service.moderated", EntityType: "service",
			EntityID: id.String(), Metadata: map[string]any{"status": status, "note": note}})
	})
}

// ---------- favourites ----------

type Favorites struct {
	Providers []provider.Profile `json:"providers"`
	Services  []Listing          `json:"services"`
}

func (s *Service) Favorites(ctx context.Context, p auth.Principal, providers *provider.Service) (*Favorites, error) {
	rows, err := s.pool.Query(ctx, ListingSelect+`JOIN favorite_services f ON f.service_id = s.id WHERE f.user_id = $1 AND s.deleted_at IS NULL ORDER BY f.created_at DESC`, p.UserID)
	if err != nil {
		return nil, err
	}
	services, err := CollectListings(rows)
	if err != nil {
		return nil, err
	}
	idRows, err := s.pool.Query(ctx, `SELECT provider_id FROM favorite_providers WHERE user_id = $1 ORDER BY created_at DESC`, p.UserID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(idRows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	out := &Favorites{Providers: []provider.Profile{}, Services: services}
	for _, id := range ids {
		if prof, err := providers.Public(ctx, &p, id.String()); err == nil {
			out.Providers = append(out.Providers, *prof)
		}
	}
	return out, nil
}

func (s *Service) SetFavorite(ctx context.Context, p auth.Principal, kind string, id uuid.UUID, on bool) error {
	var q string
	switch {
	case kind == "providers" && on:
		q = `INSERT INTO favorite_providers (user_id, provider_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	case kind == "providers":
		q = `DELETE FROM favorite_providers WHERE user_id = $1 AND provider_id = $2`
	case kind == "services" && on:
		q = `INSERT INTO favorite_services (user_id, service_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	case kind == "services":
		q = `DELETE FROM favorite_services WHERE user_id = $1 AND service_id = $2`
	default:
		return apperr.NotFound("favorite type")
	}
	_, err := s.pool.Exec(ctx, q, p.UserID, id)
	if database.IsForeignKeyViolation(err) {
		return apperr.NotFound(strings.TrimSuffix(kind, "s"))
	}
	return err
}
