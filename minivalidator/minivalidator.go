package minivalidator

import (
	"sync"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/consensus"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/eth/downloader"
	"github.com/ethereum/go-ethereum/event"
	"github.com/ethereum/go-ethereum/log"
	"github.com/ethereum/go-ethereum/minivalidator/minivalidatorconfig"
)

type Backend interface {
	BlockChain() *core.BlockChain
	StartEmergencyBlockMiner(common.Address)
}

type MiniValidator struct {
	mux     *event.TypeMux
	eth     Backend
	engine  consensus.Engine
	exitCh  chan struct{}
	startCh chan struct{}
	stopCh  chan struct{}
	worker  *worker

	wg sync.WaitGroup
}

func New(eth Backend, config *minivalidatorconfig.Config, mux *event.TypeMux, engine consensus.Engine) *MiniValidator {
	log.Trace("Creating new MiniValidator")
	miniValidator := &MiniValidator{
		mux:     mux,
		eth:     eth,
		engine:  engine,
		exitCh:  make(chan struct{}),
		startCh: make(chan struct{}),
		stopCh:  make(chan struct{}),
		worker:  newWorker(config, engine, eth, false),
	}

	miniValidator.wg.Add(1)
	go miniValidator.update()
	return miniValidator
}

func (miniValidator *MiniValidator) Start() {
	log.Trace("Starting MiniValidator")
	miniValidator.startCh <- struct{}{}
}

func (miniValidator *MiniValidator) Stop() {
	log.Trace("Stopping MiniValidator")
	miniValidator.stopCh <- struct{}{}
}

func (miniValidator *MiniValidator) Close() {
	log.Trace("Closing MiniValidator")
	close(miniValidator.exitCh)
	miniValidator.wg.Wait()
}

func (miniValidator *MiniValidator) Running() bool {
	return miniValidator.worker.isRunning()
}

// func (miniValidator *MiniValidator) InTurn() bool {
// 	return miniValidator.worker.inTurn()
// }

func (miniValidator *MiniValidator) update() {
	log.Trace("Updating MiniValidator")
	defer miniValidator.wg.Done()

	events := miniValidator.mux.Subscribe(downloader.StartEvent{}, downloader.DoneEvent{}, downloader.FailedEvent{})
	defer func() {
		if !events.Closed() {
			events.Unsubscribe()
		}
	}()

	shouldStart := false
	canStart := true
	dlEventCh := events.Chan()
	for {
		select {
		case ev := <-dlEventCh:
			if ev == nil {
				// Unsubscription done, stop listening
				dlEventCh = nil
				continue
			}
			switch ev.Data.(type) {
			case downloader.StartEvent:
				wasMining := miniValidator.Running()
				miniValidator.worker.stop()
				canStart = false
				if wasMining {
					// Resume mining after sync was finished
					shouldStart = true
					log.Info("Mining aborted due to sync")
				}
				miniValidator.worker.syncing.Store(true)

			case downloader.FailedEvent:
				canStart = true
				if shouldStart {
					miniValidator.worker.start()
				}
				miniValidator.worker.syncing.Store(false)

			case downloader.DoneEvent:
				canStart = true
				if shouldStart {
					miniValidator.worker.start()
				}
				miniValidator.worker.syncing.Store(false)

				// Stop reacting to downloader events
				events.Unsubscribe()
			}
		case <-miniValidator.startCh:
			if canStart {
				miniValidator.worker.start()
			}
			shouldStart = true
		case <-miniValidator.stopCh:
			shouldStart = false
			miniValidator.worker.stop()
		case <-miniValidator.exitCh:
			miniValidator.worker.close()
			return
		}
	}
}
