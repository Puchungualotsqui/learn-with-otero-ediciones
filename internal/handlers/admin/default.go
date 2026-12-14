package admin

import (
	"frontend/dto"
	"frontend/internal/render"
	"frontend/templates/body"
	"frontend/templates/components/admin/adminHome"
	"net/http"
)

var options []*dto.AdminOption = []*dto.AdminOption{
	&dto.AdminOption{
		Title:       "Gestión de Usuarios",
		Description: "Ver y modificar información de los usuarios",
		SubUrl:      "user",
		SubOptions: []*dto.AdminSubOptionSlot{
			&dto.AdminSubOptionSlot{
				Title: "Modificar",
				Url:   "modify",
			},
			&dto.AdminSubOptionSlot{
				Title: "Buscar",
				Url:   "search",
			},
		},
	},
	&dto.AdminOption{
		Title:       "Clases",
		Description: "Crear, buscar y administrar clases",
		SubUrl:      "class",
		SubOptions: []*dto.AdminSubOptionSlot{
			&dto.AdminSubOptionSlot{
				Title: "Crear",
				Url:   "create",
			},
			&dto.AdminSubOptionSlot{
				Title: "Modificar",
				Url:   "modify",
			},
			&dto.AdminSubOptionSlot{
				Title: "Buscar",
				Url:   "search",
			},
		},
	},
	&dto.AdminOption{
		Title:       "Gestión de Materias",
		Description: "Crear, editar y administrar materias y sus códigos de activación",
		SubUrl:      "subject",
		SubOptions: []*dto.AdminSubOptionSlot{
			&dto.AdminSubOptionSlot{
				Title: "Administrar",
				Url:   "manage",
			},
			&dto.AdminSubOptionSlot{
				Title: "Renombrar",
				Url:   "rename",
			},
			&dto.AdminSubOptionSlot{
				Title: "Códigos",
				Url:   "codes",
			},
		},
	},
	&dto.AdminOption{
		Title:       "Colegios",
		Description: "Administrar los colegios disponibles en el registro",
		SubUrl:      "school",
		SubOptions: []*dto.AdminSubOptionSlot{
			&dto.AdminSubOptionSlot{
				Title: "Administrar",
				Url:   "manage",
			},
		},
	},
	&dto.AdminOption{
		Title:       "Recursos",
		Description: "Agregar y ocultar materiales y archivos",
		SubUrl:      "asset",
		SubOptions: []*dto.AdminSubOptionSlot{
			&dto.AdminSubOptionSlot{
				Title: "Administrar",
				Url:   "manage",
			},
		},
	},
}

func HandleAdminDefault(w http.ResponseWriter, r *http.Request) {

	render.RenderWithLayout(w, r, adminHome.AdminHome(options), body.Home)
}
