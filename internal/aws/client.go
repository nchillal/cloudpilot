package aws

import (
	"context"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/guardduty"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/sts"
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

	cloudwatchClients     sync.Map
	cloudwatchLogsClients sync.Map
	eksClients            sync.Map
	rdsClients            sync.Map
	lambdaClients         sync.Map
	elbClients            sync.Map
	cfnClients            sync.Map
	route53Clients        sync.Map // global service; key "_global_"
	cloudtrailClients     sync.Map
	guarddutyClients      sync.Map
	configClients         sync.Map
	stsClients            sync.Map // global; key "_global_"

	baseConfig aws.Config
	mu         sync.Mutex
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

// GetCloudWatchClient returns a cached CloudWatch client for the given region.
func (cp *ClientPool) GetCloudWatchClient(region string) *cloudwatch.Client {
	if v, ok := cp.cloudwatchClients.Load(region); ok {
		return v.(*cloudwatch.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.cloudwatchClients.Load(region); ok {
		return v.(*cloudwatch.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := cloudwatch.NewFromConfig(regionCfg)
	cp.cloudwatchClients.Store(region, client)
	return client
}

// GetCloudWatchLogsClient returns a cached CloudWatch Logs client for the given region.
func (cp *ClientPool) GetCloudWatchLogsClient(region string) *cloudwatchlogs.Client {
	if v, ok := cp.cloudwatchLogsClients.Load(region); ok {
		return v.(*cloudwatchlogs.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.cloudwatchLogsClients.Load(region); ok {
		return v.(*cloudwatchlogs.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := cloudwatchlogs.NewFromConfig(regionCfg)
	cp.cloudwatchLogsClients.Store(region, client)
	return client
}

// GetEKSClient returns a cached EKS client for the given region.
func (cp *ClientPool) GetEKSClient(region string) *eks.Client {
	if v, ok := cp.eksClients.Load(region); ok {
		return v.(*eks.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.eksClients.Load(region); ok {
		return v.(*eks.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := eks.NewFromConfig(regionCfg)
	cp.eksClients.Store(region, client)
	return client
}

// GetRDSClient returns a cached RDS client for the given region.
func (cp *ClientPool) GetRDSClient(region string) *rds.Client {
	if v, ok := cp.rdsClients.Load(region); ok {
		return v.(*rds.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.rdsClients.Load(region); ok {
		return v.(*rds.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := rds.NewFromConfig(regionCfg)
	cp.rdsClients.Store(region, client)
	return client
}

// GetLambdaClient returns a cached Lambda client for the given region.
func (cp *ClientPool) GetLambdaClient(region string) *lambda.Client {
	if v, ok := cp.lambdaClients.Load(region); ok {
		return v.(*lambda.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.lambdaClients.Load(region); ok {
		return v.(*lambda.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := lambda.NewFromConfig(regionCfg)
	cp.lambdaClients.Store(region, client)
	return client
}

// GetELBClient returns a cached ELBv2 client for the given region.
func (cp *ClientPool) GetELBClient(region string) *elasticloadbalancingv2.Client {
	if v, ok := cp.elbClients.Load(region); ok {
		return v.(*elasticloadbalancingv2.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.elbClients.Load(region); ok {
		return v.(*elasticloadbalancingv2.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := elasticloadbalancingv2.NewFromConfig(regionCfg)
	cp.elbClients.Store(region, client)
	return client
}

// GetCFNClient returns a cached CloudFormation client for the given region.
func (cp *ClientPool) GetCFNClient(region string) *cloudformation.Client {
	if v, ok := cp.cfnClients.Load(region); ok {
		return v.(*cloudformation.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.cfnClients.Load(region); ok {
		return v.(*cloudformation.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := cloudformation.NewFromConfig(regionCfg)
	cp.cfnClients.Store(region, client)
	return client
}

// GetRoute53Client returns a cached Route 53 client (global service).
func (cp *ClientPool) GetRoute53Client() *route53.Client {
	const key = "_global_"
	if v, ok := cp.route53Clients.Load(key); ok {
		return v.(*route53.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.route53Clients.Load(key); ok {
		return v.(*route53.Client)
	}
	client := route53.NewFromConfig(cp.baseConfig)
	cp.route53Clients.Store(key, client)
	return client
}

// GetCloudTrailClient returns a cached CloudTrail client for the given region.
func (cp *ClientPool) GetCloudTrailClient(region string) *cloudtrail.Client {
	if v, ok := cp.cloudtrailClients.Load(region); ok {
		return v.(*cloudtrail.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.cloudtrailClients.Load(region); ok {
		return v.(*cloudtrail.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := cloudtrail.NewFromConfig(regionCfg)
	cp.cloudtrailClients.Store(region, client)
	return client
}

// GetGuardDutyClient returns a cached GuardDuty client for the given region.
func (cp *ClientPool) GetGuardDutyClient(region string) *guardduty.Client {
	if v, ok := cp.guarddutyClients.Load(region); ok {
		return v.(*guardduty.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.guarddutyClients.Load(region); ok {
		return v.(*guardduty.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := guardduty.NewFromConfig(regionCfg)
	cp.guarddutyClients.Store(region, client)
	return client
}

// GetConfigServiceClient returns a cached Config Service client for the given region.
func (cp *ClientPool) GetConfigServiceClient(region string) *configservice.Client {
	if v, ok := cp.configClients.Load(region); ok {
		return v.(*configservice.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.configClients.Load(region); ok {
		return v.(*configservice.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := configservice.NewFromConfig(regionCfg)
	cp.configClients.Store(region, client)
	return client
}

// GetSTSClient returns a cached STS client. STS is regional but
// CloudPilot only needs it for GetCallerIdentity which works against
// the base config region.
func (cp *ClientPool) GetSTSClient() *sts.Client {
	const key = "_global_"
	if v, ok := cp.stsClients.Load(key); ok {
		return v.(*sts.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.stsClients.Load(key); ok {
		return v.(*sts.Client)
	}
	client := sts.NewFromConfig(cp.baseConfig)
	cp.stsClients.Store(key, client)
	return client
}
