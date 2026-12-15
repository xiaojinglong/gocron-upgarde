package models

import (
	"github.com/go-xorm/xorm"
)

// 主机
type Host struct {
	Id                          int16  `json:"id" xorm:"smallint pk autoincr"`
	Name                        string `json:"name" xorm:"varchar(64) notnull"`                // 主机名称
	Alias                       string `json:"alias" xorm:"varchar(32) notnull default '' "`   // 主机别名
	Port                        int    `json:"port" xorm:"notnull default 5921"`               // 主机端口
	Remark                      string `json:"remark" xorm:"varchar(100) notnull default '' "` // 备注
	StandalonePlatform          string `json:"standalone_platform" xorm:"varchar(16) notnull default '' 'standalone_platform'"`
	NodeKeyCiphertext           string `json:"-" xorm:"varchar(160) notnull default '' 'node_key_ciphertext'"`
	HasNodeKey                  bool   `json:"has_node_key" xorm:"-"`
	PendingNodeKeyCiphertext    string `json:"-" xorm:"varchar(160) notnull default '' 'pending_node_key_ciphertext'"`
	NodeKeyRotationGeneration   int64  `json:"grace_generation" xorm:"bigint notnull default 0 'node_key_rotation_generation'"`
	NodeCertFingerprint         string `json:"-" xorm:"varchar(64) notnull default '' 'node_cert_fingerprint'"`
	PreviousNodeKeyCiphertext   string `json:"-" xorm:"varchar(160) notnull default '' 'previous_node_key_ciphertext'"`
	PreviousNodeCertFingerprint string `json:"-" xorm:"varchar(64) notnull default '' 'previous_node_cert_fingerprint'"`
	GraceUntil                  int64  `json:"grace_until" xorm:"bigint notnull default 0 'grace_until'"`
	HasPendingNodeKeyRotation   bool   `json:"has_pending_node_key_rotation" xorm:"-"`
	BaseModel                   `json:"-" xorm:"-"`
	Selected                    bool `json:"-" xorm:"-"`
}

// 新增
func (host *Host) Create() (insertId int16, err error) {
	_, err = Db.Insert(host)
	if err == nil {
		insertId = host.Id
	}

	return
}

func (host *Host) UpdateBean(id int16) (int64, error) {
	// Never write address columns while a pending key is tied to this endpoint.
	n, err := Db.ID(id).Where(pendingNodeKeyColumn + " = '' AND " + standalonePlatformColumn + " = ''").Cols("name,alias,port,remark").Update(host)
	if err != nil || n != 0 {
		return n, err
	}
	current := &Host{}
	found, err := Db.ID(id).Get(current)
	if err != nil || !found {
		return 0, err
	}
	if current.StandalonePlatform != "" && (current.Name != host.Name || current.Port != host.Port) {
		return 0, ErrStandaloneIdentityRequired
	}
	if current.PendingNodeKeyCiphertext != "" && (current.Name != host.Name || current.Port != host.Port) {
		return 0, ErrHostNodeKeyRotationConflict
	}
	// A no-op UPDATE may report zero rows on MySQL. A metadata-only write
	// is safe even if a rotation starts while we process that result.
	if current.Name == host.Name && current.Port == host.Port {
		return Db.ID(id).Where("name = ? AND port = ?", host.Name, host.Port).Cols("alias,remark").Update(host)
	}
	// A pending rotation may have finished between the first UPDATE and the
	// read. Report a retryable conflict rather than silently dropping edits.
	return 0, ErrHostNodeKeyRotationConflict
}

// 更新
func (host *Host) Update(id int, data CommonMap) (int64, error) {
	return Db.Table(host).ID(id).Update(data)
}

// 删除
func (host *Host) Delete(id int) (int64, error) {
	var affected int64
	_, err := Db.Transaction(func(session *xorm.Session) (interface{}, error) {
		if _, err := session.Where("host_id = ?", id).Delete(new(HostProgram)); err != nil {
			return nil, err
		}
		n, err := session.Id(id).Delete(new(Host))
		affected = n
		return nil, err
	})
	return affected, err
}

func (host *Host) Find(id int) error {
	_, err := Db.Id(id).Get(host)
	host.HasNodeKey = host.NodeKeyCiphertext != ""
	host.HasPendingNodeKeyRotation = host.PendingNodeKeyCiphertext != ""

	return err
}

func (host *Host) NameExists(name string, id int16) (bool, error) {
	if id == 0 {
		count, err := Db.Where("name = ?", name).Count(&Host{})
		return count > 0, err
	}

	count, err := Db.Where("name = ? AND id != ?", name, id).Count(&Host{})
	return count > 0, err
}

func (host *Host) List(params CommonMap) ([]Host, error) {
	host.parsePageAndPageSize(params)
	list := make([]Host, 0)
	session := Db.Desc("id")
	host.parseWhere(session, params)
	err := session.Limit(host.PageSize, host.pageLimitOffset()).Find(&list)
	for i := range list {
		list[i].HasNodeKey = list[i].NodeKeyCiphertext != ""
		list[i].HasPendingNodeKeyRotation = list[i].PendingNodeKeyCiphertext != ""
	}

	return list, err
}

func (host *Host) AllList() ([]Host, error) {
	list := make([]Host, 0)
	err := Db.Cols("name,port").Desc("id").Find(&list)

	return list, err
}

func (host *Host) Total(params CommonMap) (int64, error) {
	session := Db.NewSession()
	host.parseWhere(session, params)
	return session.Count(host)
}

// 解析where
func (host *Host) parseWhere(session *xorm.Session, params CommonMap) {
	if len(params) == 0 {
		return
	}
	id, ok := params["Id"]
	if ok && id.(int) > 0 {
		session.And("id = ?", id)
	}
	name, ok := params["Name"]
	if ok && name.(string) != "" {
		session.And("name = ?", name)
	}
}
