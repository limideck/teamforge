package main

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/limideck/teamforge/internal/agent"
	"github.com/limideck/teamforge/internal/config"
	skills "github.com/limideck/teamforge/internal/skills"
)

const cliSkillsUserID = "1"

func cliUserSkillsDir(snap *config.Snapshot) (string, error) {
	userDir, err := agent.SetupUserWorkspace(config.TeamForgeHome(), cliSkillsUserID, snap.AgentID)
	if err != nil {
		return "", err
	}
	return agent.UserSkillsDir(agent.UserDataDir(userDir)), nil
}

func setupSkillStore(db *pgxpool.Pool) *skills.PGStore {
	return skills.New(db)
}
