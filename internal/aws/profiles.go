package aws

import "github.com/nchillal/aws_profiles"

// ListProfiles returns the names of all AWS profiles found in the local
// AWS configuration files (~/.aws/config and ~/.aws/credentials).
func ListProfiles() ([]string, error) {
	return aws_profiles.ListAWSProfiles()
}
