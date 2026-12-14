package agentclient_test

import (
	"testing"

	"finance-sys/internal/agentclient"
	"finance-sys/internal/domain"

	"github.com/stretchr/testify/require"
)

func TestValidateResponseAcceptsValidSkillHash(t *testing.T) {
	response := &agentclient.ResolveDocumentResponse{
		SchemaVersion: agentclient.ResponseSchemaVersion,
		AgentVersion:  "test-agent",
		Status:        agentclient.AgentStatusResolved,
		RawIntents:    []agentclient.AgentRawIntent{testRawIntent("新易盛")},
		Debug: agentclient.AgentDebug{
			SkillName:    "instrument_resolution",
			SkillVersion: "instrument-resolution-m5-v1",
			SkillHash:    "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		},
	}

	require.NoError(t, agentclient.ValidateResponse(response, agentclient.ResponseSchemaVersion))
}

func TestValidateResponseRejectsInvalidSkillHash(t *testing.T) {
	response := &agentclient.ResolveDocumentResponse{
		SchemaVersion: agentclient.ResponseSchemaVersion,
		AgentVersion:  "test-agent",
		Status:        agentclient.AgentStatusResolved,
		RawIntents:    []agentclient.AgentRawIntent{testRawIntent("新易盛")},
		Debug: agentclient.AgentDebug{
			SkillName:    "instrument_resolution",
			SkillVersion: "instrument-resolution-m5-v1",
			SkillHash:    "sha256:NOT-LOWERCASE-HEX",
		},
	}

	require.ErrorContains(t, agentclient.ValidateResponse(response, agentclient.ResponseSchemaVersion), "agent debug.skill_hash")
}

func TestValidateResponseChecksParticipationType(t *testing.T) {
	labelled := testRawIntent("新易盛")
	labelled.ParticipationType = domain.ParticipationTypeHold
	unlabelled := testRawIntent("中际旭创")
	response := &agentclient.ResolveDocumentResponse{
		SchemaVersion: agentclient.ResponseSchemaVersion,
		AgentVersion:  "test-agent",
		Status:        agentclient.AgentStatusResolved,
		RawIntents:    []agentclient.AgentRawIntent{labelled, unlabelled},
	}
	require.NoError(t, agentclient.ValidateResponse(response, agentclient.ResponseSchemaVersion))

	candidate := testCandidatePlanInput("新易盛", "300502.SZ", "300502", "新易盛")
	candidate.ParticipationType = "hold"
	response.CandidatePlanInput = []agentclient.AgentCandidatePlanInput{candidate}
	require.ErrorContains(t, agentclient.ValidateResponse(response, agentclient.ResponseSchemaVersion), "candidate_plan_inputs[0]: participation_type \"hold\"")
}
