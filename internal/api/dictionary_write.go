package api

import (
	"context"
	"encoding/json"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

func (h *Handler) CreateSkill(ctx context.Context, request gen.CreateSkillRequestObject) (gen.CreateSkillResponseObject, error) {
	body := request.Body
	params := model.CreateSkillParams{
		Key: body.Key, Name: body.Name, CategoryID: body.CategoryId,
		Scope: model.Scope(body.Scope), OwnerID: body.OwnerId, Active: true,
	}
	if body.Description != nil {
		params.Description = *body.Description
	}
	skill, err := h.service.CreateSkill(ctx, params)
	if err != nil {
		return nil, err
	}
	return gen.CreateSkill201JSONResponse{
		Body:    toAPISkill(skill),
		Headers: gen.CreateSkill201ResponseHeaders{Location: "/api/v1/skills/" + skill.ID.String()},
	}, nil
}

func (h *Handler) PatchSkill(ctx context.Context, request gen.PatchSkillRequestObject) (gen.PatchSkillResponseObject, error) {
	body := request.Body
	params := model.PatchSkillParams{Name: body.Name, CategoryID: body.CategoryId, Active: body.Active}
	// Пропущенное поле оставляет params.Description равным nil и сохраняет прежнее описание.
	if body.Description != nil {
		var description *string
		if err := json.Unmarshal(body.Description, &description); err != nil {
			return nil, badRequest("description must be a string or null")
		}
		if description == nil {
			// Явный JSON null очищает описание через запись пустой строки.
			empty := ""
			description = &empty
		}
		params.Description = description
	}
	skill, err := h.service.PatchSkill(ctx, request.Id, params)
	if err != nil {
		return nil, err
	}
	return gen.PatchSkill200JSONResponse(toAPISkill(skill)), nil
}

func (h *Handler) CreateSkillCategory(ctx context.Context, request gen.CreateSkillCategoryRequestObject) (gen.CreateSkillCategoryResponseObject, error) {
	category, err := h.service.CreateSkillCategory(ctx, model.CreateSkillCategoryParams{
		Key: request.Body.Key, Name: request.Body.Name,
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateSkillCategory201JSONResponse{
		Body:    toAPISkillCategory(category),
		Headers: gen.CreateSkillCategory201ResponseHeaders{Location: "/api/v1/skill-categories/" + category.ID.String()},
	}, nil
}

func (h *Handler) PatchSkillCategory(ctx context.Context, request gen.PatchSkillCategoryRequestObject) (gen.PatchSkillCategoryResponseObject, error) {
	category, err := h.service.UpdateSkillCategory(ctx, request.Id, request.Body.Name)
	if err != nil {
		return nil, err
	}
	return gen.PatchSkillCategory200JSONResponse(toAPISkillCategory(category)), nil
}
