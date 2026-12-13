package files

import "time"

const (
	BatchCreated   = "CREATED"
	BatchUploading = "UPLOADING"
	BatchVerifying = "VERIFYING"
	BatchReady     = "READY"
	BatchCompleted = "COMPLETED"
	BatchFailed    = "FAILED"
	BatchDeleted   = "DELETED"

	FilePending   = "PENDING"
	FileUploading = "UPLOADING"
	FileVerifying = "VERIFYING"
	FileCompleted = "COMPLETED"
	FileFailed    = "FAILED"
	FileDeleted   = "DELETED"

	UploadOpen      = "OPEN"
	UploadVerifying = "VERIFYING"
	UploadCompleted = "COMPLETED"
	UploadFailed    = "FAILED"
	UploadDiscarded = "DISCARDED"
	UploadExpired   = "EXPIRED"

	UploadChannelInternalService = "INTERNAL_SERVICE"
	UploadChannelWeb             = "WEB"

	ChecksumMD5    = "md5"
	ChecksumSHA256 = "sha256"
)

type Principal struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Issuer string `json:"issuer,omitempty"`
}

type OriginalSource struct {
	DeviceType  string     `json:"deviceType,omitempty"`
	DeviceID    string     `json:"deviceId,omitempty"`
	Reference   string     `json:"reference,omitempty"`
	CollectedAt *time.Time `json:"collectedAt,omitempty"`
}

type DeleteRecord struct {
	Actor  Principal `json:"actor"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

type Checksum struct {
	Algorithm string `json:"algorithm"`
	Value     string `json:"value"`
}

type Batch struct {
	ID             string         `json:"id"`
	Namespace      string         `json:"namespace"`
	Status         string         `json:"status"`
	Producer       Principal      `json:"producer"`
	UploadChannel  string         `json:"uploadChannel"`
	OriginalSource OriginalSource `json:"originalSource"`
	FileIDs        []string       `json:"fileIds"`
	TotalBytes     int64          `json:"totalBytes"`
	CreatedAt      time.Time      `json:"createdAt"`
	UpdatedAt      time.Time      `json:"updatedAt"`
	CompletedAt    *time.Time     `json:"completedAt,omitempty"`
	Deleted        *DeleteRecord  `json:"deleted,omitempty"`
}

type File struct {
	ID               string        `json:"id"`
	BatchID          string        `json:"batchId"`
	UploadID         string        `json:"uploadId"`
	ItemKey          string        `json:"itemKey"`
	Role             string        `json:"role"`
	GroupKey         string        `json:"groupKey,omitempty"`
	RelatedItemKey   string        `json:"relatedItemKey,omitempty"`
	SequenceNo       *int          `json:"sequenceNo,omitempty"`
	SegmentStartMs   *int64        `json:"segmentStartMs,omitempty"`
	SegmentEndMs     *int64        `json:"segmentEndMs,omitempty"`
	OriginalName     string        `json:"originalName"`
	MimeType         string        `json:"mimeType"`
	SizeBytes        int64         `json:"sizeBytes"`
	ExpectedChecksum Checksum      `json:"expectedChecksum"`
	SHA256           string        `json:"sha256,omitempty"`
	Status           string        `json:"status"`
	ReceivedBytes    int64         `json:"receivedBytes"`
	CreatedAt        time.Time     `json:"createdAt"`
	UpdatedAt        time.Time     `json:"updatedAt"`
	TransferComplete *time.Time    `json:"transferCompletedAt,omitempty"`
	Failure          string        `json:"failure,omitempty"`
	Deleted          *DeleteRecord `json:"deleted,omitempty"`
	IsPacked         bool          `json:"-"`
}

type ChunkReceipt struct {
	Index      int       `json:"index"`
	SizeBytes  int64     `json:"sizeBytes"`
	SHA256     string    `json:"sha256"`
	ReceivedAt time.Time `json:"receivedAt"`
}

type Upload struct {
	ID                string                  `json:"id"`
	FileID            string                  `json:"fileId"`
	Status            string                  `json:"status"`
	ChunkSizeBytes    int64                   `json:"chunkSizeBytes"`
	ChunkCount        int                     `json:"chunkCount"`
	Chunks            map[string]ChunkReceipt `json:"chunks"`
	CreatedAt         time.Time               `json:"createdAt"`
	UpdatedAt         time.Time               `json:"updatedAt"`
	IdleExpiresAt     time.Time               `json:"idleExpiresAt"`
	AbsoluteExpiresAt time.Time               `json:"absoluteExpiresAt"`
	Failure           string                  `json:"failure,omitempty"`
	IsPacked          bool                    `json:"-"`
}

type Grant struct {
	Hash      string    `json:"hash"`
	Kind      string    `json:"kind"`
	TargetID  string    `json:"targetId"`
	Subject   Principal `json:"subject"`
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedAt time.Time `json:"createdAt"`
}

type Retention struct {
	ID          string     `json:"id"`
	FileID      string     `json:"fileId"`
	Holder      Principal  `json:"holder"`
	HolderLabel string     `json:"holderLabel,omitempty"`
	Permanent   bool       `json:"permanent"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

type RetainFileRequest struct {
	RetentionID string `json:"retentionId,omitempty"`
	Permanent   bool   `json:"permanent,omitempty"`
	Holder      string `json:"holder,omitempty"`
	TTLSeconds  int64  `json:"ttlSeconds,omitempty"`
}

type ReleaseFileRequest struct {
	RetentionID string `json:"retentionId,omitempty"`
	Holder      string `json:"holder,omitempty"`
}

type IdempotencyRecord struct {
	RequestHash string    `json:"requestHash"`
	BatchID     string    `json:"batchId"`
	CreatedAt   time.Time `json:"createdAt,omitempty"`
	ExpiresAt   time.Time `json:"expiresAt,omitempty"`
}

type State struct {
	PackedUploads   map[string]bool              `json:"packedUploads,omitempty"`
	PhysicalDeleted map[string]time.Time         `json:"physicalDeleted,omitempty"`
	Batches         map[string]*Batch            `json:"batches"`
	Files           map[string]*File             `json:"files"`
	Uploads         map[string]*Upload           `json:"uploads"`
	Grants          map[string]*Grant            `json:"grants"`
	Retentions      map[string]*Retention        `json:"retentions"`
	Idempotency     map[string]IdempotencyRecord `json:"idempotency"`
}

func newState() State {
	return State{
		PackedUploads:   map[string]bool{},
		PhysicalDeleted: map[string]time.Time{},
		Batches:         map[string]*Batch{},
		Files:           map[string]*File{},
		Uploads:         map[string]*Upload{},
		Grants:          map[string]*Grant{},
		Retentions:      map[string]*Retention{},
		Idempotency:     map[string]IdempotencyRecord{},
	}
}

type FileDeclaration struct {
	ItemKey          string   `json:"itemKey"`
	Role             string   `json:"role"`
	GroupKey         string   `json:"groupKey,omitempty"`
	RelatedItemKey   string   `json:"relatedItemKey,omitempty"`
	SequenceNo       *int     `json:"sequenceNo,omitempty"`
	SegmentStartMs   *int64   `json:"segmentStartMs,omitempty"`
	SegmentEndMs     *int64   `json:"segmentEndMs,omitempty"`
	OriginalName     string   `json:"originalName"`
	MimeType         string   `json:"mimeType"`
	SizeBytes        int64    `json:"sizeBytes"`
	ExpectedChecksum Checksum `json:"expectedChecksum"`
}

type CreateBatchRequest struct {
	Namespace      string            `json:"namespace"`
	OriginalSource OriginalSource    `json:"originalSource"`
	ChunkSizeBytes int64             `json:"chunkSizeBytes,omitempty"`
	Files          []FileDeclaration `json:"files"`
}

type Capability struct {
	Token     string    `json:"token"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type DownloadURL struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// DeleteFileCondition makes a destructive request conditional on the exact
// ownership tuple recorded when the file was created. It is a consistency
// guard for service-owned files, not a replacement for authorization.
type DeleteFileCondition struct {
	BatchID   string
	UploadID  string
	Namespace string
}

func (c DeleteFileCondition) Empty() bool {
	return c.BatchID == "" && c.UploadID == "" && c.Namespace == ""
}

type FileWithUpload struct {
	File       File       `json:"file"`
	Upload     Upload     `json:"upload"`
	Credential Capability `json:"uploadCredential"`
}

type BatchResponse struct {
	Batch Batch            `json:"batch"`
	Files []FileWithUpload `json:"files"`
}

type BatchView struct {
	Batch Batch  `json:"batch"`
	Files []File `json:"files"`
}

type ListFilesResponse struct {
	Items      []File `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

type BatchFileGroup struct {
	Batch Batch  `json:"batch"`
	Files []File `json:"files"`
}

type ListBatchFilesResponse struct {
	TotalCount int              `json:"total_count"`
	Items      []BatchFileGroup `json:"items"`
	NextCursor string           `json:"nextCursor,omitempty"`
}

type Fault struct {
	Status  int
	Code    string
	Message string
}

func (f *Fault) Error() string { return f.Message }
