package sessionadapter

import "github.com/RedHuang-0622/seelex/contract/dto"

func sessionStatusOfRecord(wire dto.SessionRecordStatus) dto.SessionStatus {
	if wire == dto.SessionRecordStatusActive {
		return dto.SessionStatusIdle
	}
	if status, ok := dto.ParseSessionStatus(string(wire)); ok {
		return status
	}
	return dto.SessionStatusUnknown
}
