package testhelper

import (
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
)

type SetupOrgAndUsersForTestingResult struct {
	Org   model.Org
	Users []model.User
}

func SetupOrgAndUsersForTesting() (SetupOrgAndUsersForTestingResult, error) {
	result := SetupOrgAndUsersForTestingResult{}

	/* 🧑🏻‍💻 Create Org */
	org, createOrgErr := model.CreateOrg(database.DB, "USS Voyager")
	if createOrgErr != nil {
		return result, createOrgErr
	}

	result.Org = org

	user1, err1 := model.CreateOrgUser(database.DB, org.ID, "Kathryn", "k.janeway@voyager.trek")
	if err1 != nil {
		return result, err1
	}

	user2, err2 := model.CreateOrgUser(database.DB, org.ID, "Chakotay", "chakotay@voyager.trek")
	if err2 != nil {
		return result, err2
	}

	user3, err3 := model.CreateOrgUser(database.DB, org.ID, "Tuvok", "tuvok@voyager.trek")
	if err3 != nil {
		return result, err3
	}

	user4, err4 := model.CreateOrgUser(database.DB, org.ID, "Seven of Nine", "seven.nine@voyager.trek")
	if err4 != nil {
		return result, err4
	}

	result.Users = []model.User{user1, user2, user3, user4}

	return result, nil
}
