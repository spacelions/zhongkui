// query_report.go holds ReportQuery, the front-door piece that reads a
// finished AI run's output file and translates it into zk's Report.

package ai

import "github.com/spacelions/zhongkui/internal/ai/internal/agy"

// ReportQuery reads and translates one finished AI run's output file.
type ReportQuery struct{}

// NewReportQuery returns a ReportQuery for zk's configured AI rooms.
func NewReportQuery() ReportQuery { return ReportQuery{} }

// Report reads fileName inside outputDir for vendor and translates it into
// zk's Report. An unknown vendor fails with ErrVendor before reading any file.
func (ReportQuery) Report(
	vendor, outputDir, fileName string,
) (Report, error) {
	if err := checkVendor(vendor); err != nil {
		return Report{}, err
	}
	rep, err := agy.Report(outputDir, fileName)
	if err != nil {
		return Report{}, err
	}
	return Report{
		Done:    rep.Done,
		Failure: rep.Failure,
		Result:  rep.Result,
		Session: rep.Session,
	}, nil
}
