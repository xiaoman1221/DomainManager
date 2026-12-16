package services

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"DomainManager/config"
	"DomainManager/database"
	"DomainManager/models"
)

const maxScheduledIntervalMinutes = 366 * 24 * 60

var (
	schedulerMu   sync.Mutex
	maintenanceMu sync.RWMutex
	maintenanceFn func()
)

// SetMaintenance registers the domain refresh and expiry job run on each tick.
func SetMaintenance(fn func()) {
	maintenanceMu.Lock()
	maintenanceFn = fn
	maintenanceMu.Unlock()
}

const schedulerTick = 1 * time.Minute

// StartScheduler launches the background job runner. Due tasks are executed
// once shortly after startup and then on a one-minute tick. The first run is
// delayed a few seconds so the HTTP server is ready before any push fires.
func StartScheduler() {
	go func() {
		time.Sleep(10 * time.Second)
		RunDueScheduledTasks()
		ticker := time.NewTicker(schedulerTick)
		defer ticker.Stop()
		for range ticker.C {
			RunDueScheduledTasks()
		}
	}()
	log.Println("scheduler started")
}

// RunDueScheduledTasks executes every enabled task whose interval has elapsed.
func RunDueScheduledTasks() {
	if !schedulerMu.TryLock() {
		log.Printf("[scheduler] previous tick still running")
		return
	}
	defer schedulerMu.Unlock()

	maintenanceMu.RLock()
	fn := maintenanceFn
	maintenanceMu.RUnlock()
	if fn != nil {
		fn()
	}

	var tasks []models.ScheduledTask
	if err := database.DB.Where("enabled = ?", true).Find(&tasks).Error; err != nil {
		log.Printf("[scheduler] failed to load tasks: %v", err)
		return
	}
	now := time.Now()
	for _, t := range tasks {
		if !IsScheduledTaskDue(t, now) {
			continue
		}
		if err := RunScheduledTaskNow(t); err != nil {
			log.Printf("[scheduler] task %d (%s) failed: %v", t.ID, t.Name, err)
			continue
		}
	}
}

// IsScheduledTaskDue reports whether a task should run at the given time.
// Tasks that never ran are always due.
func IsScheduledTaskDue(task models.ScheduledTask, now time.Time) bool {
	if task.LastRunAt == nil {
		return true
	}
	return now.Sub(*task.LastRunAt) >= taskInterval(task.IntervalMinutes)
}

func taskInterval(minutes int) time.Duration {
	if minutes <= 0 {
		minutes = models.ScheduledTaskIntervalDefault
	}
	if minutes > maxScheduledIntervalMinutes {
		minutes = maxScheduledIntervalMinutes
	}
	return time.Duration(minutes) * time.Minute
}

// RunScheduledTaskNow executes a task immediately and records the run time.
func RunScheduledTaskNow(task models.ScheduledTask) error {
	var err error
	switch task.Type {
	case models.ScheduledTaskTypeSystemInfo:
		err = pushSystemInfoToUser(task.UserID)
	default:
		err = fmt.Errorf("unsupported scheduled task type %q", task.Type)
	}
	if err != nil {
		return err
	}
	now := time.Now()
	if dbErr := database.DB.Model(&task).Update("last_run_at", now).Error; dbErr != nil {
		log.Printf("[scheduler] failed to update last_run_at for task %d: %v", task.ID, dbErr)
	}
	return nil
}

// pushSystemInfoToUser builds the system-information report and sends it
// through every enabled notification channel owned by the user.
func pushSystemInfoToUser(userID uint) error {
	var channels []models.NotificationChannel
	if err := database.DB.Where("user_id = ? AND enabled = ?", userID, true).Find(&channels).Error; err != nil {
		return err
	}
	if len(channels) == 0 {
		return nil // nothing to send
	}

	title := "系统信息定时推送"
	content := BuildSystemInfoReport(userID)
	svc := NewNotificationService()
	failed := 0
	for _, ch := range channels {
		cfg := ApplyGlobalSMTPDefaults(ch.Type, ch.Config)
		sendErr := svc.SendByType(ch.Type, cfg, title, content)
		logEntry := models.NotificationLog{
			ChannelID: ch.ID,
			Title:     title,
			Content:   content,
			Status:    "success",
		}
		if sendErr != nil {
			failed++
			logEntry.Status = "failed"
			logEntry.Error = sendErr.Error()
		}
		if dbErr := database.DB.Create(&logEntry).Error; dbErr != nil {
			log.Printf("[scheduler] failed to save notification log: %v", dbErr)
		}
	}
	if failed == len(channels) {
		return fmt.Errorf("all notification channels failed")
	}
	return nil
}

// BuildSystemInfoReport returns a plain-text snapshot of the system state.
func BuildSystemInfoReport(userID uint) string {
	now := time.Now()

	var domains, certs, registrars int64
	database.DB.Model(&models.Domain{}).Where("user_id = ?", userID).Count(&domains)
	database.DB.Model(&models.Certificate{}).Where("user_id = ?", userID).Count(&certs)
	database.DB.Model(&models.Registrar{}).Where("user_id = ?", userID).Count(&registrars)

	var domainsExpiring, certsExpiring int64
	database.DB.Model(&models.Domain{}).
		Where("user_id = ? AND "+DomainExpiring30SQL, userID).
		Count(&domainsExpiring)
	database.DB.Model(&models.Certificate{}).
		Where("user_id = ? AND "+CertExpiring30SQL, userID).
		Count(&certsExpiring)

	var b strings.Builder
	b.WriteString("【系统信息】\n")
	b.WriteString(fmt.Sprintf("生成时间：%s\n", now.Format("2006-01-02 15:04:05")))
	b.WriteString(fmt.Sprintf("域名总数：%d（30天内到期 %d）\n", domains, domainsExpiring))
	b.WriteString(fmt.Sprintf("证书总数：%d（30天内到期 %d）\n", certs, certsExpiring))
	b.WriteString(fmt.Sprintf("注册商数量：%d\n", registrars))
	b.WriteString(fmt.Sprintf("系统版本：%s\n", config.Version))
	return b.String()
}
