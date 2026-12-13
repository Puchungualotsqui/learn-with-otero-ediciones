package body

import (
	"strconv"

	"frontend/database/models"
)

// settingsFormAttrs is the shared Alpine state for each settings form. It tracks
// whether any field differs from its initial value (so the "Guardar" button only
// activates after a real change) and whether the confirmation modal is open.
const settingsFormAttrs = `{ dirty: false, modal: false, check() { this.dirty = Array.from(this.$el.querySelectorAll('[data-field]')).some(el => { if (el.type === 'checkbox') { return el.checked !== (el.dataset.initial === 'true'); } return (el.value || '') !== (el.dataset.initial || ''); }); } }`

const (
	settingsLabelClass   = "text-sm font-medium text-gray-700 mb-1"
	settingsInputClass   = "w-full px-4 py-3 rounded-xl bg-white border border-gray-200 focus:ring-2 focus:ring-red-500 focus:outline-none text-gray-800"
	settingsPrimaryBtn   = "px-5 py-2 rounded-full bg-gradient-to-r from-red-500 to-red-700 text-white font-semibold shadow hover:scale-[1.01] transform transition duration-200 cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
	settingsSecondaryBtn = "px-4 py-2 rounded-full border border-gray-300 text-gray-600 font-medium hover:bg-gray-50 transition cursor-pointer"
)

func settingsInitialSchoolID(user *models.User) string {
	if len(user.Schools) > 0 && user.Schools[0] != nil {
		return strconv.Itoa(user.Schools[0].ID)
	}
	return ""
}

func settingsInitialGrade(user *models.User) string {
	if len(user.Grades) > 0 {
		return user.Grades[0]
	}
	return ""
}

func settingsBool(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
