package service

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

var cashbackWake = make(chan struct{}, 1)

func WakeCashbackWorker() {
	select {
	case cashbackWake <- struct{}{}:
	default:
	}
}

// Only an explicit admin confirmation or retry puts a snapshot into running state.
// A periodic scan also recovers confirmed work after a process or database restart.
func RunCashbackWorker() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := processConfirmedCashbacks(); err != nil {
			common.SysError("cashback worker: " + err.Error())
		}
		select {
		case <-ticker.C:
		case <-cashbackWake:
		}
	}
}

func processConfirmedCashbacks() error {
	ids, err := model.RunningCashbackIDs()
	if err != nil {
		return err
	}
	for _, id := range ids {
		for {
			items, err := model.PendingCashbackItems(id)
			if err != nil {
				return err
			}
			for _, item := range items {
				if err := model.CreditCashbackItem(item); err != nil {
					if markErr := model.FailCashbackItem(item, err.Error()); markErr != nil {
						return markErr
					}
				}
			}
			if len(items) == 0 {
				break
			}
		}
	}
	return nil
}
