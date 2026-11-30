package master

import (
 "fmt"
 "math"
 "net/http/httptest"
 "path/filepath"
 "sync"
 "testing"
 "time"

 "github.com/gin-gonic/gin"
 "github.com/glebarez/sqlite"
 "gorm.io/gorm"
 "gorm.io/gorm/logger"
)

func trafficTestApp(t *testing.T)*App{
 t.Helper()
 db,err:=gorm.Open(sqlite.Open(filepath.Join(t.TempDir(),"traffic.db")),&gorm.Config{Logger:logger.Default.LogMode(logger.Silent)})
 if err!=nil{t.Fatal(err)}
 sql,err:=db.DB();if err!=nil{t.Fatal(err)};sql.SetMaxOpenConns(1);t.Cleanup(func(){sql.Close()})
 if err:=db.AutoMigrate(&ServerMetric{},&Server{});err!=nil{t.Fatal(err)}
 a:=&App{DB:db}
 if err:=a.InitTraffic();err!=nil{t.Fatal(err)}
 return a
}
func trafficAt(s string)time.Time{v,err:=time.Parse(time.RFC3339,s);if err!=nil{panic(err)};return v}
func trafficRecord(t *testing.T,a *App,sid string,rx,tx uint64,at time.Time){t.Helper();if err:=a.RecordTraffic(sid,rx,tx,at);err!=nil{t.Fatal(err)}}
func trafficReport(t *testing.T,a *App,month string)*TrafficReport{t.Helper();r,err:=a.QueryTraffic("s",month);if err!=nil{t.Fatal(err)};return r}

func TestTrafficResetRestartAndOrdering(t *testing.T){
 a:=trafficTestApp(t);at:=trafficAt("2026-09-01T12:00:00Z")
 trafficRecord(t,a,"s",100,200,at)
 trafficRecord(t,a,"s",160,280,at.Add(time.Minute))
 // Master restart: no in-memory baseline.
 a=&App{DB:a.DB}
 trafficRecord(t,a,"s",10,300,at.Add(2*time.Minute))
 trafficRecord(t,a,"s",40,350,at.Add(3*time.Minute))
 trafficRecord(t,a,"s",9000,9000,at.Add(time.Minute))
 trafficRecord(t,a,"s",9000,9000,at.Add(3*time.Minute))
 r:=trafficReport(t,a,"2026-09")
 if r.RX!="90" || r.TX!="150" || len(r.Days)!=1 || r.Days[0].Samples!=4 || r.Days[0].Resets!=1 || r.ObservedSeconds!=120{t.Fatalf("bad report %+v days=%+v",r,r.Days)}
}
func TestTrafficUTCMonthBoundaryAndGap(t *testing.T){
 a:=trafficTestApp(t)
 trafficRecord(t,a,"s",100,100,trafficAt("2026-08-31T23:59:30Z"))
 trafficRecord(t,a,"s",160,180,trafficAt("2026-09-01T08:00:30+08:00"))
 trafficRecord(t,a,"s",200,220,trafficAt("2026-09-01T01:00:30Z"))
 aug:=trafficReport(t,a,"2026-08");sep:=trafficReport(t,a,"2026-09")
 if aug.RX!="0" || sep.RX!="100" || sep.TX!="120" || sep.Days[0].BoundaryIntervals!=1 || sep.Days[0].Gaps!=1 || sep.ObservedSeconds!=0{t.Fatalf("bad boundary report %+v %+v",sep,sep.Days)}
 if sep.Basis!=TrafficBasis || sep.Attribution!=TrafficAttribution || sep.Timezone!="UTC"{t.Fatal("missing semantics")}
}
func TestTrafficUint64AndAggregateOverflow(t *testing.T){
 a:=trafficTestApp(t);at:=trafficAt("2026-09-01T12:00:00Z")
 for i,v:=range []uint64{0,math.MaxUint64,0,math.MaxUint64}{trafficRecord(t,a,"s",v,v,at.Add(time.Duration(i)*time.Second))}
 r:=trafficReport(t,a,"2026-09")
 if r.RX!="36893488147419103230" || r.TX!=r.RX{t.Fatalf("overflow: %+v",r)}
}
func TestTrafficBackfillIdempotentAndRetention(t *testing.T){
 a:=trafficTestApp(t);at:=trafficAt("2026-09-01T00:00:00Z")
 // Intentionally insert out of chronological order.
 for _,i:=range []int{2,0,1}{if err:=a.DB.Create(&ServerMetric{ServerID:"s",NetworkRx:uint64(100+i*50),NetworkTx:uint64(100+i*20),CreatedAt:at.Add(time.Duration(i)*time.Minute)}).Error;err!=nil{t.Fatal(err)}}
 for i:=0;i<2;i++{if err:=a.InitTraffic();err!=nil{t.Fatal(err)}}
 if err:=a.DB.Where("1 = 1").Delete(&ServerMetric{}).Error;err!=nil{t.Fatal(err)}
 r:=trafficReport(t,a,"2026-09")
 if r.RX!="100" || r.TX!="40" || r.Days[0].Samples!=3 || r.CoveragePercent<=0{t.Fatalf("retention lost totals %+v",r)}
 if r.FirstSample==nil || !r.FirstSample.Equal(at) || !r.LastSample.Equal(at.Add(2*time.Minute)){t.Fatal("wrong sample bounds")}
}
func TestTrafficBackfillBatchBoundary(t *testing.T){
 a:=trafficTestApp(t);at:=trafficAt("2026-09-01T00:00:00Z")
 rows:=make([]ServerMetric,502)
 for i:=range rows{rows[i]=ServerMetric{ServerID:"s",NetworkRx:uint64(i),NetworkTx:uint64(i*2),CreatedAt:at.Add(time.Duration(i)*time.Second)}}
 if err:=a.DB.CreateInBatches(rows,100).Error;err!=nil{t.Fatal(err)}
 if err:=a.InitTraffic();err!=nil{t.Fatal(err)}
 r:=trafficReport(t,a,"2026-09");if r.RX!="501"||r.Days[0].Samples!=502{t.Fatalf("bad batch %+v",r)}
}
func TestTrafficTransactionRollback(t *testing.T){
 a:=trafficTestApp(t);at:=trafficAt("2026-09-01T00:00:00Z")
 trafficRecord(t,a,"s",10,10,at)
 if err:=a.DB.Model(&TrafficDay{}).Where("server_id = ?","s").Update("rx","corrupt").Error;err!=nil{t.Fatal(err)}
 if err:=a.RecordTraffic("s",20,20,at.Add(time.Minute));err==nil{t.Fatal("corrupt total accepted")}
 var p TrafficCheckpoint;if err:=a.DB.First(&p).Error;err!=nil{t.Fatal(err)}
 if p.RX!="10"||!p.At.Equal(at){t.Fatal("checkpoint advanced after failed aggregation")}
}
func TestTrafficConcurrentDuplicate(t *testing.T){
 a:=trafficTestApp(t);at:=trafficAt("2026-09-01T00:00:00Z")
 trafficRecord(t,a,"s",10,10,at)
 var wg sync.WaitGroup;errs:=make(chan error,10)
 for i:=0;i<10;i++{wg.Add(1);go func(){defer wg.Done();errs<-a.RecordTraffic("s",20,30,at.Add(time.Minute))}()}
 wg.Wait();close(errs);for err:=range errs{if err!=nil{t.Fatal(err)}}
 r:=trafficReport(t,a,"2026-09");if r.RX!="10"||r.Days[0].Samples!=2{t.Fatal("duplicate counted")}
}
func TestTrafficValidationAndHandler(t *testing.T){
 a:=trafficTestApp(t)
 if err:=a.RecordTraffic("",1,1,time.Now());err==nil{t.Fatal("empty server accepted")}
 if err:=a.RecordTraffic("s",1,1,time.Time{});err==nil{t.Fatal("zero time accepted")}
 if err:=a.DB.Create(&Server{ID:"s",Name:"test"}).Error;err!=nil{t.Fatal(err)}
 gin.SetMode(gin.TestMode);r:=gin.New();r.GET("/servers/:id/traffic",a.handleTraffic)
 for _,tt:=range []struct{path string;code int}{{"/servers/s/traffic?month=2026-09",200},{"/servers/missing/traffic?month=2026-09",404},{"/servers/s/traffic?month=2026-13",400},{"/servers/s/traffic?month=2026-9",400},{"/servers/s/traffic?month=0000-01",400}}{
  t.Run(fmt.Sprint(tt.code,tt.path),func(t *testing.T){w:=httptest.NewRecorder();r.ServeHTTP(w,httptest.NewRequest("GET",tt.path,nil));if w.Code!=tt.code{t.Fatalf("%d %s",w.Code,w.Body.String())}})
 }
 empty:=trafficReport(t,a,"2026-09");if empty.FirstSample!=nil||empty.LastSample!=nil||len(empty.Days)!=0{t.Fatal("empty report pretends coverage")}
}
func TestTrafficSummaryTodayAndTotal(t *testing.T){
 a:=trafficTestApp(t)
 today:=time.Now().UTC().Format("2006-01-02")
 yesterday:=time.Now().UTC().Add(-24*time.Hour).Format("2006-01-02")
 mk:=func(sid,day,rx,tx string){if err:=a.DB.Create(&TrafficDay{ServerID:sid,Day:day,RX:rx,TX:tx,Samples:2}).Error;err!=nil{t.Fatal(err)}}
 mk("s1",yesterday,"100","200");mk("s1",today,"50","60");mk("s2",yesterday,"7","8")
 items,err:=a.QueryTrafficSummary();if err!=nil{t.Fatal(err)}
 byID:=map[string]TrafficSummary{};for _,it:=range items{byID[it.ServerID]=it}
 if byID["s1"].TodayRX!="50"||byID["s1"].TodayTX!="60"||byID["s1"].TotalRX!="150"||byID["s1"].TotalTX!="260"{t.Fatalf("bad s1 %+v",byID["s1"])}
 if byID["s2"].TodayRX!="0"||byID["s2"].TotalRX!="7"{t.Fatalf("bad s2 %+v",byID["s2"])}
 if byID["s1"].Day!=today{t.Fatal("wrong day")}
 gin.SetMode(gin.TestMode);r:=gin.New();r.GET("/traffic/summary",a.handleTrafficSummary)
 w:=httptest.NewRecorder();r.ServeHTTP(w,httptest.NewRequest("GET","/traffic/summary",nil))
 if w.Code!=200{t.Fatalf("%d %s",w.Code,w.Body.String())}
}
func TestTrafficHourlyIncrementAndDuplicateTimestamp(t *testing.T){
 a:=trafficTestApp(t)
 base:=time.Now().UTC().Truncate(time.Hour)
 mk:=func(h,m int,rx,tx uint64){if err:=a.DB.Create(&ServerMetric{ServerID:"dup",NetworkRx:rx,NetworkTx:tx,CreatedAt:base.Add(time.Duration(h)*time.Hour).Add(time.Duration(m)*time.Minute)}).Error;err!=nil{t.Fatal(err)}}
 // 窗口外基线（同一时间戳重复，落在查询范围内但不进 bucket）。
 mk(-3,51,100,100);mk(-3,51,100,100)
 // 同小时：RX 下降计 0，TX 正常增量，Resets+1。
 mk(-2,10,100,100);mk(-2,20,90,110)
 // 重复时间戳：数值不同也应整段忽略，不得污染后续基线。
 mk(-2,20,95,115)
 // 后续有效样本应以 90/110 为基线，而不是被重复样本改写的 95/115。
 mk(-1,10,120,140)
 r,err:=a.QueryHourly("dup",3);if err!=nil{t.Fatal(err)}
 if len(r.Buckets)!=3{t.Fatalf("expect 3 buckets, got %+v",r)}
 if r.Buckets[0].RX!="0"||r.Buckets[0].TX!="10"||r.Buckets[0].Resets!=1||r.Buckets[0].Samples!=2{t.Fatalf("directional reset %+v",r.Buckets[0])}
 if r.Buckets[1].RX!="30"||r.Buckets[1].TX!="30"||r.Buckets[1].Resets!=0||r.Buckets[1].Samples!=1{t.Fatalf("duplicate polluted baseline %+v",r.Buckets[1])}
 if r.Buckets[2].Samples!=0||r.Buckets[2].RX!="0"{t.Fatalf("current hour should be empty %+v",r.Buckets[2])}
}
func TestTrafficHourlyBucketsAndHandler(t *testing.T){
 a:=trafficTestApp(t)
 base:=time.Now().UTC().Truncate(time.Hour)
 mk:=func(h,m int,rx,tx uint64){if err:=a.DB.Create(&ServerMetric{ServerID:"s",NetworkRx:rx,NetworkTx:tx,CreatedAt:base.Add(time.Duration(h)*time.Hour).Add(time.Duration(m)*time.Minute)}).Error;err!=nil{t.Fatal(err)}}
 // 整点前一样本（窗口外，只做增量基线，不计 bucket）。
 mk(-3,55,100,100);mk(-2,10,150,180);mk(-2,40,200,260)
 // 计数器下降：该区间丢弃并计 reset。
 mk(-1,5,50,60);mk(-1,35,120,160)
 r,err:=a.QueryHourly("s",3);if err!=nil{t.Fatal(err)}
 if len(r.Buckets)!=3{t.Fatalf("expect 3 buckets, got %+v",r)}
 if r.Buckets[0].RX!="100"||r.Buckets[0].TX!="160"||r.Buckets[0].Samples!=2{t.Fatalf("bad hour bucket %+v",r.Buckets[0])}
 if r.Buckets[1].RX!="70"||r.Buckets[1].TX!="100"||r.Buckets[1].Resets!=1||r.Buckets[1].Samples!=2{t.Fatalf("reset not handled %+v",r.Buckets[1])}
 if r.Buckets[2].Samples!=0||r.Buckets[2].RX!="0"{t.Fatalf("current hour should be empty %+v",r.Buckets[2])}
 if _,err:=a.QueryHourly("s",0);err==nil{t.Fatal("hours=0 accepted")}
 if _,err:=a.QueryHourly("s",169);err==nil{t.Fatal("hours=169 accepted")}
 if err:=a.DB.Create(&Server{ID:"s",Name:"test"}).Error;err!=nil{t.Fatal(err)}
 gin.SetMode(gin.TestMode);hr:=gin.New();hr.GET("/servers/:id/traffic/hourly",a.handleTrafficHourly)
 for _,tt:=range []struct{path string;code int}{{"/servers/s/traffic/hourly",200},{"/servers/s/traffic/hourly?hours=72",200},{"/servers/s/traffic/hourly?hours=0",400},{"/servers/s/traffic/hourly?hours=169",400},{"/servers/s/traffic/hourly?hours=abc",400},{"/servers/missing/traffic/hourly",404}}{
  t.Run(fmt.Sprint(tt.code,tt.path),func(t *testing.T){w:=httptest.NewRecorder();hr.ServeHTTP(w,httptest.NewRequest("GET",tt.path,nil));if w.Code!=tt.code{t.Fatalf("%d %s",w.Code,w.Body.String())}})
 }
}
