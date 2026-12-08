package test_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/budgets"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/gruntwork-io/terratest/modules/terraform"
	test_structure "github.com/gruntwork-io/terratest/modules/test-structure"
	"github.com/kr/pretty"
)

// setupAWSAndPreserveAlias configures an AWS session and sets up a deferred
// restore of the current IAM account alias so tests leave the account unchanged.
func setupAWSAndPreserveAlias(t *testing.T, region string) *budgets.Client {
	t.Helper()

	cfg, err := config.LoadDefaultConfig(
		context.TODO(),
		config.WithRegion(region),
	)
	if err != nil {
		t.Fatal(err)
	}

	iamSvc := iam.NewFromConfig(cfg)
	aa, err := iamSvc.ListAccountAliases(context.TODO(), &iam.ListAccountAliasesInput{})
	if err != nil {
		t.Fatal(err)
	}

	if len(aa.AccountAliases) > 1 {
		t.Fatal("well that is unexpected")
	}

	if len(aa.AccountAliases) > 0 {
		accountAlias := aa.AccountAliases[0]
		t.Cleanup(func() { restoreAccountAlias(t, cfg, accountAlias) })
	}

	budgetsSvc := budgets.NewFromConfig(cfg)
	return budgetsSvc
}

// restoreAccountAlias idempotently sets the account alias back to target.
// AWS accounts hold at most one alias, so if the target is already set we
// no-op; if a different alias is set we delete it before creating.
func restoreAccountAlias(t *testing.T, cfg aws.Config, target string) {
	t.Helper()
	svc := iam.NewFromConfig(cfg)

	current, err := svc.ListAccountAliases(context.TODO(), &iam.ListAccountAliasesInput{})
	if err != nil {
		t.Fatal(err)
	}

	if len(current.AccountAliases) > 0 && current.AccountAliases[0] == target {
		return
	}
	if len(current.AccountAliases) > 0 {
		existing := current.AccountAliases[0]
		if _, delErr := svc.DeleteAccountAlias(
			context.TODO(),
			&iam.DeleteAccountAliasInput{AccountAlias: &existing},
		); delErr != nil {
			t.Fatal(delErr)
		}
	}

	t.Log("Setting account alias: " + target)
	if _, createErr := svc.CreateAccountAlias(
		context.TODO(),
		&iam.CreateAccountAliasInput{AccountAlias: &target},
	); createErr != nil {
		t.Fatal(createErr)
	}
}

func TestDefaults(t *testing.T) {
	ctx := context.Background()
	budgetsSvc := setupAWSAndPreserveAlias(t, "us-east-1")

	// Setup terratest
	rootFolder := "../"
	terraformFolderRelativeToRoot := "examples/complete"

	tempTestFolder := test_structure.CopyTerraformFolderToTemp(t, rootFolder, terraformFolderRelativeToRoot)

	terraformOptions := &terraform.Options{
		// The path to where our Terraform code is located
		TerraformDir: tempTestFolder,
		Upgrade:      false,
		VarFiles:     []string{"complete.tfvars"},
	}

	// At the end of the test, run `terraform destroy` to clean up any resources that were created
	defer terraform.DestroyContext(t, ctx, terraformOptions)

	// This will run `terraform init` and `terraform apply` and fail the test if there are any errors
	terraform.InitAndApplyContext(t, ctx, terraformOptions)

	pretty.Print(terraform.OutputAllContext(t, ctx, terraformOptions))

	// Verify the billing budget
	assertBudget(t, budgetsSvc, terraformOptions, "1.0")
}

func TestDualStack(t *testing.T) {
	ctx := context.Background()
	budgetsSvc := setupAWSAndPreserveAlias(t, "us-east-1")

	// Setup terratest
	rootFolder := "../"
	terraformFolderRelativeToRoot := "examples/complete"

	tempTestFolder := test_structure.CopyTerraformFolderToTemp(t, rootFolder, terraformFolderRelativeToRoot)

	terraformOptions := &terraform.Options{
		TerraformDir: tempTestFolder,
		Upgrade:      false,
		VarFiles:     []string{"dual-stack.tfvars"},
	}

	defer terraform.DestroyContext(t, ctx, terraformOptions)

	terraform.InitAndApplyContext(t, ctx, terraformOptions)

	pretty.Print(terraform.OutputAllContext(t, ctx, terraformOptions))

	// Verify IPv6 CIDR is assigned to the VPC
	vpcIPv6CIDR := terraform.OutputContext(t, ctx, terraformOptions, "vpc_ipv6_cidr_block")
	if vpcIPv6CIDR == "" {
		t.Fatal(makediff("non-empty vpc_ipv6_cidr_block", vpcIPv6CIDR))
	}

	// Verify public subnets have IPv6 CIDRs
	publicIPv6CIDRs := terraform.OutputListContext(t, ctx, terraformOptions, "vpc_public_subnet_ipv6_cidr_blocks")
	if len(publicIPv6CIDRs) == 0 {
		t.Fatal(makediff("non-empty vpc_public_subnet_ipv6_cidr_blocks", publicIPv6CIDRs))
	}

	// Verify private subnets have IPv6 CIDRs
	privateIPv6CIDRs := terraform.OutputListContext(t, ctx, terraformOptions, "vpc_private_subnet_ipv6_cidr_blocks")
	if len(privateIPv6CIDRs) == 0 {
		t.Fatal(makediff("non-empty vpc_private_subnet_ipv6_cidr_blocks", privateIPv6CIDRs))
	}

	// Dual-stack creates an egress-only IGW for private subnet IPv6 traffic
	egressOnlyIGW := terraform.OutputContext(t, ctx, terraformOptions, "vpc_egress_only_internet_gateway_id")
	if egressOnlyIGW == "" {
		t.Fatal(makediff("non-empty vpc_egress_only_internet_gateway_id", egressOnlyIGW))
	}

	// Verify the billing budget
	assertBudget(t, budgetsSvc, terraformOptions, "1.0")
}

func TestIPv6Only(t *testing.T) {
	ctx := context.Background()
	budgetsSvc := setupAWSAndPreserveAlias(t, "us-east-1")

	// Setup terratest
	rootFolder := "../"
	terraformFolderRelativeToRoot := "examples/ipv6-only"

	tempTestFolder := test_structure.CopyTerraformFolderToTemp(t, rootFolder, terraformFolderRelativeToRoot)

	terraformOptions := &terraform.Options{
		TerraformDir: tempTestFolder,
		Upgrade:      false,
		VarFiles:     []string{"ipv6-only.tfvars"},
	}

	defer terraform.DestroyContext(t, ctx, terraformOptions)

	terraform.InitAndApplyContext(t, ctx, terraformOptions)

	pretty.Print(terraform.OutputAllContext(t, ctx, terraformOptions))

	// Verify IPv6 CIDR is assigned to the VPC
	vpcIPv6CIDR := terraform.OutputContext(t, ctx, terraformOptions, "vpc_ipv6_cidr_block")
	if vpcIPv6CIDR == "" {
		t.Fatal(makediff("non-empty vpc_ipv6_cidr_block", vpcIPv6CIDR))
	}

	// Verify public subnets have IPv6 CIDRs
	publicIPv6CIDRs := terraform.OutputListContext(t, ctx, terraformOptions, "vpc_public_subnet_ipv6_cidr_blocks")
	if len(publicIPv6CIDRs) == 0 {
		t.Fatal(makediff("non-empty vpc_public_subnet_ipv6_cidr_blocks", publicIPv6CIDRs))
	}

	// Verify private subnets have IPv6 CIDRs
	privateIPv6CIDRs := terraform.OutputListContext(t, ctx, terraformOptions, "vpc_private_subnet_ipv6_cidr_blocks")
	if len(privateIPv6CIDRs) == 0 {
		t.Fatal(makediff("non-empty vpc_private_subnet_ipv6_cidr_blocks", privateIPv6CIDRs))
	}

	// Verify egress-only IGW is created (IPv6-only mode)
	egressOnlyIGW := terraform.OutputContext(t, ctx, terraformOptions, "vpc_egress_only_internet_gateway_id")
	if egressOnlyIGW == "" {
		t.Fatal(makediff("non-empty vpc_egress_only_internet_gateway_id", egressOnlyIGW))
	}

	// Verify the billing budget
	assertBudget(t, budgetsSvc, terraformOptions, "1.0")
}

func assertBudget(t *testing.T, budgetsSvc *budgets.Client, terraformOptions *terraform.Options, expectedLimit string) {
	ctx := context.Background()
	t.Helper()

	budgetName := terraform.OutputContext(t, ctx, terraformOptions, "aws_budgets_budget_monthly_total_name")
	budgetAccount := terraform.OutputContext(t, ctx, terraformOptions, "aws_budgets_budget_monthly_total_account")

	budgetDesc, err := budgetsSvc.DescribeBudget(context.TODO(), &budgets.DescribeBudgetInput{
		AccountId:  &budgetAccount,
		BudgetName: &budgetName,
	})

	if err != nil {
		t.Fatal(err)
	}

	if budgetDesc.Budget.BudgetType != "COST" {
		t.Fatal(makediff("COST", budgetDesc.Budget.BudgetType))
	}

	if *budgetDesc.Budget.BudgetLimit.Amount != expectedLimit {
		t.Fatal(makediff(expectedLimit, *budgetDesc.Budget.BudgetLimit.Amount))
	}
}

func makediff(want interface{}, got interface{}) string {
	s := fmt.Sprintf("\nwant: %# v", pretty.Formatter(want))
	s = fmt.Sprintf("%s\ngot: %# v", s, pretty.Formatter(got))
	diffs := pretty.Diff(want, got)
	s = fmt.Sprintf("%s\ndifferences: ", s)
	for _, d := range diffs {
		s = fmt.Sprintf("%s\n  - %s", s, d)
	}
	return s
}
