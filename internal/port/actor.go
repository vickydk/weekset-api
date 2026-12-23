package port

import "github.com/vickydk/weekset-api/internal/domain/membership"

// ActorOf is the signed-in person with every membership row.
func ActorOf(userID string, rows []MembershipView) membership.Actor {
	actor := membership.Actor{UserID: userID, Memberships: make([]membership.Membership, 0, len(rows))}
	for _, row := range rows {
		item := membership.Membership{
			FitnessCenterID: row.FitnessCenterID, Role: membership.Role(row.Role),
			Status: membership.Status(row.Status), BranchID: row.BranchID,
		}
		for _, branch := range row.Branches {
			item.BranchIDs = append(item.BranchIDs, branch.ID)
		}
		actor.Memberships = append(actor.Memberships, item)
	}
	return actor
}
