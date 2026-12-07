package seaplanecommon

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/google/uuid"
)

var ErrAssumeRole = errors.New("customer role assumption failed")

// Assumer implements the shared workload -> jump role -> customer installer
// role chain. The customer account is the only source of ExternalId.
type Assumer struct {
	workload aws.Config
	config   Config
	newSTS   STSFactory
}

func NewAssumer(workload aws.Config, cfg Config, newSTS STSFactory) (*Assumer, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if workload.Region == "" {
		return nil, fmt.Errorf("service region is required for installer-role assumption")
	}
	if newSTS == nil {
		newSTS = func(c aws.Config) STSAPI { return sts.NewFromConfig(c) }
	}
	return &Assumer{workload: workload.Copy(), config: cfg, newSTS: newSTS}, nil
}

func (a *Assumer) Assume(ctx context.Context, association Association, accountID string) (aws.Config, error) {
	if err := association.Validate(a.config.EnvironmentID, accountID); err != nil {
		return aws.Config{}, err
	}
	jump := a.workload.Copy()
	jump.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(
		a.newSTS(a.workload.Copy()),
		a.config.JumpRoleARN,
		assumeRoleOptions(nil),
	))
	if _, err := jump.Credentials.Retrieve(ctx); err != nil {
		return aws.Config{}, fmt.Errorf("%w: jump hop: %w", ErrAssumeRole, err)
	}
	customer := a.workload.Copy()
	customer.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(
		a.newSTS(jump),
		association.InstallerRoleARN,
		assumeRoleOptions(aws.String(accountID)),
	))
	if _, err := customer.Credentials.Retrieve(ctx); err != nil {
		return aws.Config{}, fmt.Errorf("%w: installer hop: %w", ErrAssumeRole, err)
	}
	return customer, nil
}

func (a *Assumer) AssumeInstallerRole(ctx context.Context, association Association, accountID string) error {
	_, err := a.Assume(ctx, association, accountID)
	return err
}

func assumeRoleOptions(externalID *string) func(*stscreds.AssumeRoleOptions) {
	return func(options *stscreds.AssumeRoleOptions) {
		options.RoleSessionName = "seaplane-" + uuid.NewString()
		options.Duration = time.Hour
		options.ExternalID = externalID
	}
}
