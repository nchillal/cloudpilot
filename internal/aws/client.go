package aws

import (
	"context"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

// ClientPool manages reusable AWS clients per region. Clients are cached
// after first creation so that repeated calls for the same region avoid
// redundant allocations.
type ClientPool struct {
	ec2Clients            sync.Map // map[string]*ec2.Client
	ssmClients            sync.Map // map[string]*ssm.Client
	secretsManagerClients sync.Map // map[string]*secretsmanager.Client
	iamClients            sync.Map // map[string]*iam.Client — key "" for global
	s3Clients             sync.Map // map[string]*s3.Client
	kmsClients            sync.Map // map[string]*kms.Client
	baseConfig            aws.Config
	mu                    sync.Mutex
}

// NewClientPool loads the shared AWS configuration for the given profile
// and returns a ready-to-use ClientPool.
func NewClientPool(ctx context.Context, awsProfile string) (*ClientPool, error) {
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithSharedConfigProfile(awsProfile),
	)
	if err != nil {
		return nil, err
	}

	return &ClientPool{
		baseConfig: cfg,
	}, nil
}

// GetEC2Client returns a cached EC2 client for the requested region. If no
// client exists yet it creates one using double-check locking to avoid
// duplicate work under concurrent access.
func (cp *ClientPool) GetEC2Client(region string) *ec2.Client {
	// Fast path: already cached.
	if v, ok := cp.ec2Clients.Load(region); ok {
		return v.(*ec2.Client)
	}

	// Slow path: acquire lock and check again before creating.
	cp.mu.Lock()
	defer cp.mu.Unlock()

	if v, ok := cp.ec2Clients.Load(region); ok {
		return v.(*ec2.Client)
	}

	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region

	client := ec2.NewFromConfig(regionCfg)
	cp.ec2Clients.Store(region, client)

	return client
}

// GetSSMClient returns a cached SSM client for the requested region.
func (cp *ClientPool) GetSSMClient(region string) *ssm.Client {
	if v, ok := cp.ssmClients.Load(region); ok {
		return v.(*ssm.Client)
	}

	cp.mu.Lock()
	defer cp.mu.Unlock()

	if v, ok := cp.ssmClients.Load(region); ok {
		return v.(*ssm.Client)
	}

	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region

	client := ssm.NewFromConfig(regionCfg)
	cp.ssmClients.Store(region, client)

	return client
}

// GetSecretsManagerClient returns a cached Secrets Manager client for the requested region.
func (cp *ClientPool) GetSecretsManagerClient(region string) *secretsmanager.Client {
	if v, ok := cp.secretsManagerClients.Load(region); ok {
		return v.(*secretsmanager.Client)
	}

	cp.mu.Lock()
	defer cp.mu.Unlock()

	if v, ok := cp.secretsManagerClients.Load(region); ok {
		return v.(*secretsmanager.Client)
	}

	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region

	client := secretsmanager.NewFromConfig(regionCfg)
	cp.secretsManagerClients.Store(region, client)

	return client
}

// GetIAMClient returns a cached IAM client. IAM is a global service so no
// region parameter is needed — the base config region is used.
func (cp *ClientPool) GetIAMClient() *iam.Client {
	const key = "_global_"
	if v, ok := cp.iamClients.Load(key); ok {
		return v.(*iam.Client)
	}

	cp.mu.Lock()
	defer cp.mu.Unlock()

	if v, ok := cp.iamClients.Load(key); ok {
		return v.(*iam.Client)
	}

	client := iam.NewFromConfig(cp.baseConfig)
	cp.iamClients.Store(key, client)

	return client
}

// GetS3Client returns a cached S3 client for the requested region.
func (cp *ClientPool) GetS3Client(region string) *s3.Client {
	if v, ok := cp.s3Clients.Load(region); ok {
		return v.(*s3.Client)
	}

	cp.mu.Lock()
	defer cp.mu.Unlock()

	if v, ok := cp.s3Clients.Load(region); ok {
		return v.(*s3.Client)
	}

	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region

	client := s3.NewFromConfig(regionCfg)
	cp.s3Clients.Store(region, client)

	return client
}

// GetGlobalS3Client returns an S3 client using the base config region,
// used for global operations like ListBuckets.
func (cp *ClientPool) GetGlobalS3Client() *s3.Client {
	return cp.GetS3Client(cp.baseConfig.Region)
}

// GetKMSClient returns a cached KMS client for the requested region.
func (cp *ClientPool) GetKMSClient(region string) *kms.Client {
	if v, ok := cp.kmsClients.Load(region); ok {
		return v.(*kms.Client)
	}

	cp.mu.Lock()
	defer cp.mu.Unlock()

	if v, ok := cp.kmsClients.Load(region); ok {
		return v.(*kms.Client)
	}

	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region

	client := kms.NewFromConfig(regionCfg)
	cp.kmsClients.Store(region, client)

	return client
}
