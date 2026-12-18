package dto

import (
	"testing"
	"time"

	"github.com/heliantheons/hermes/internal/models"
)

func TestNewRelationshipResponseExposesMutationIdentifier(t *testing.T) {
	t.Parallel()

	createdAt := time.Date(2026, time.August, 26, 12, 0, 0, 0, time.UTC)
	response := NewRelationshipResponse(&models.Relationship{
		ID:        42,
		ServiceID: "hermes",
		Entity:    "user:user-1",
		Relation:  "viewer",
		Target:    "resource:resource-1",
		CreatedAt: createdAt,
	})

	if response.RelationshipID != 42 || response.SubjectType != "user" || response.SubjectID != "user-1" || response.ObjectType != "resource" || response.ObjectID != "resource-1" {
		t.Fatalf("unexpected relationship response = %+v", response)
	}
}
