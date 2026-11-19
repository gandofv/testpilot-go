package platform

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func (a *App) stepsList(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("caseId"), 10, 64)
	data := a.Store.Snapshot()
	steps := make([]Step, 0, len(data.Steps))
	for _, x := range data.Steps {
		if id == 0 || x.CaseID == id {
			steps = append(steps, x)
		}
	}
	send(w, 200, steps)
}
func validStep(s Step) error {
	if s.CaseID <= 0 {
		return errors.New("请选择用例")
	}
	if strings.TrimSpace(s.Description) == "" || len(s.Description) > 500 {
		return errors.New("步骤描述不能为空且不得超过500字符")
	}
	if s.Order < 1 || s.Order > 1000 {
		return errors.New("步骤顺序为 1-1000")
	}
	return nil
}
func caseExists(d *Data, id int64) bool {
	for _, x := range d.Cases {
		if x.ID == id {
			return true
		}
	}
	return false
}
func (a *App) stepsCreate(w http.ResponseWriter, r *http.Request) {
	var s Step
	if err := decodeJSON(r, &s); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if err := validStep(s); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err := a.Store.Update(func(d *Data) error {
		if !caseExists(d, s.CaseID) {
			return errors.New("用例不存在")
		}
		s.ID = d.ID()
		s.CreatedAt = now()
		d.Steps = append(d.Steps, s)
		return nil
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 201, s)
}
func (a *App) stepPut(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	var s Step
	if err := decodeJSON(r, &s); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if err := validStep(s); err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		if !caseExists(d, s.CaseID) {
			return errors.New("用例不存在")
		}
		for i, x := range d.Steps {
			if x.ID == id {
				s.ID = id
				s.CreatedAt = x.CreatedAt
				d.Steps[i] = s
				return nil
			}
		}
		return errors.New("步骤不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, s)
}
func (a *App) stepDelete(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	err = a.Store.Update(func(d *Data) error {
		for i, x := range d.Steps {
			if x.ID == id {
				d.Steps = append(d.Steps[:i], d.Steps[i+1:]...)
				return nil
			}
		}
		return errors.New("步骤不存在")
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 200, map[string]bool{"deleted": true})
}
