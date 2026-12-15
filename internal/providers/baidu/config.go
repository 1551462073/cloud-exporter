package baidu

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/1551462073/cloud-exporter/internal/config"
)

var regionName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var roleID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$`)

func ValidateAccount(a *config.Account) error {
	if len(a.Regions) == 0 {
		return fmt.Errorf("%s: regions required", a.ID)
	}
	for _, r := range a.Regions {
		if !regionName.MatchString(r) {
			return errors.New("invalid region")
		}
	}
	if len(a.Statistics) == 0 {
		a.Statistics = []string{"avg"}
	}
	slices.Sort(a.Statistics)
	a.Statistics = slices.Compact(a.Statistics)
	for _, stat := range a.Statistics {
		if !slices.Contains([]string{"avg", "max", "min", "sum", "count"}, stat) {
			return errors.New("invalid statistic")
		}
	}
	if a.CredentialFile != "" && (a.AKEnv != "" || a.SKEnv != "" || a.TokenEnv != "") {
		return errors.New("choose file or environment credentials")
	}
	if a.CredentialFile == "" && (a.AKEnv == "" || a.SKEnv == "") {
		return errors.New("account needs credential_file or ak_env and sk_env")
	}
	a.Products = slices.Clone(a.Products)
	for i := range a.Products {
		rule := &a.Products[i]
		rule.Statistics = slices.Clone(rule.Statistics)
		slices.Sort(rule.Statistics)
		rule.Statistics = slices.Compact(rule.Statistics)
		for _, region := range rule.Regions {
			if !regionName.MatchString(region) {
				return fmt.Errorf("产品 %s 地域无效", rule.Scope)
			}
		}
		for _, stat := range rule.Statistics {
			if !slices.Contains([]string{"avg", "max", "min", "sum", "count"}, stat) {
				return fmt.Errorf("产品 %s 统计方式无效", rule.Scope)
			}
		}
	}
	if a.Role != "" {
		owner, role, ok := strings.Cut(a.Role, "/")
		if !ok || !roleID.MatchString(owner) || !roleID.MatchString(role) {
			return errors.New("invalid role, require accountId/roleName")
		}
	}

	return nil
}

func CheckCredentials(old, next config.Account) error {
	if old.Provider == next.Provider && old.AKEnv == next.AKEnv && old.SKEnv == next.SKEnv && old.TokenEnv == next.TokenEnv && old.CredentialFile == next.CredentialFile && old.Role == next.Role {
		return nil
	}
	_, err := baseCredentials(next)
	return err
}
